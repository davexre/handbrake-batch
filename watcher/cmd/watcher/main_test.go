package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"handbrake-batch/watcher/internal/config"
	"handbrake-batch/watcher/internal/discovery"
	"handbrake-batch/watcher/internal/encode"
	"handbrake-batch/watcher/internal/inflight"
	"handbrake-batch/watcher/internal/journal"
	"handbrake-batch/watcher/internal/queue"
	"handbrake-batch/watcher/internal/selection"
	"handbrake-batch/watcher/internal/state"
)

// writeScript creates an executable shell script in t.TempDir().
func writeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// shq quotes s for safe interpolation into a shell script.
func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// findSelectionFixture locates a selection test fixture by name prefix.
func findSelectionFixture(t *testing.T, prefix string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join("..", "..", "internal", "selection", "testdata", prefix+"*.json"))
	if err != nil || len(matches) == 0 {
		t.Fatalf("fixture %s*.json not found: %v", prefix, err)
	}
	return matches[0]
}

// fakeFFProbe prints the given fixture JSON regardless of input.
func fakeFFProbe(t *testing.T, fixture string) string {
	t.Helper()
	return writeScript(t, "cat "+shq(fixture))
}

// fakeHandBrakeWriting echoes HandBrakeCLI: it streams a progress frame,
// writes the -o output file, prints the work result, and exits with code.
func fakeHandBrakeWriting(t *testing.T, code int) string {
	t.Helper()
	return writeScript(t, strings.Join([]string{
		`out=""`,
		`prev=""`,
		`for a in "$@"; do`,
		`  if [ "$prev" = "-o" ]; then out="$a"; fi`,
		`  prev="$a"`,
		`done`,
		`printf '%s\r' 'Encoding: task 1 of 1, 50.00 % (x fps)'`,
		`if [ -n "$out" ]; then : > "$out"; fi`,
		`echo 'libhb: work result = 0'`,
		`exit ` + strconv.Itoa(code),
	}, "\n"))
}

// fakeHandBrakeHanging stands in for an in-flight encode: it would run
// for a long time unless killed (as a source-change cancel does).
func fakeHandBrakeHanging(t *testing.T) string {
	t.Helper()
	return writeScript(t, strings.Join([]string{
		`out=""`,
		`prev=""`,
		`for a in "$@"; do`,
		`  if [ "$prev" = "-o" ]; then out="$a"; fi`,
		`  prev="$a"`,
		`done`,
		`printf '%s\r' 'Encoding: task 1 of 1, 10.00 % (x fps)'`,
		`sleep 30`,
		`if [ -n "$out" ]; then : > "$out"; fi`,
		`exit 0`,
	}, "\n"))
}

// stage wires the durable-state world around one source file:
// input/movie.mkv, a journal over the output dir, and a fresh queue. The
// returned cfg, queue, and journal are the pieces runJob needs.
func stage(t *testing.T, maxAttempts int) (*config.Config, *queue.Queue, *journal.Journal, string, string) {
	t.Helper()
	input, output := t.TempDir(), t.TempDir()

	cfg := &config.Config{
		InputDir:     input,
		OutputDir:    output,
		MaxAttempts:  maxAttempts,
		StabilitySec: 1,
	}

	jrnl, err := journal.Open(filepath.Join(output, ".history.jsonl"), 100)
	if err != nil {
		t.Fatalf("journal.Open: %v", err)
	}

	source := filepath.Join(input, "movie.mkv")
	if err := os.WriteFile(source, []byte("fake media"), 0o644); err != nil {
		t.Fatal(err)
	}
	final := filepath.Join(output, "movie.m4v")

	return cfg, queue.NewQueue(), jrnl, source, final
}

// newTestEncoder wires an Encoder over the standard fakes.
func newTestEncoder(t *testing.T, handBrake string) *encode.Encoder {
	t.Helper()
	return encode.NewEncoder(handBrake,
		fakeFFProbe(t, findSelectionFixture(t, "case_01_english_audio_forced_disposition")),
		"/config/preset.json", "TestPreset", false)
}

// testPaths derives the watcher's Paths for cfg, matching main's
// wiring of the three trees.
func testPaths(cfg *config.Config) *discovery.Paths {
	return discovery.NewPaths(cfg.InputDir, cfg.OutputDir, filepath.Join(cfg.OutputDir, ".processing"))
}

// processingPathFor returns the staging path the planner/worker derive
// for the source.
func processingPathFor(t *testing.T, cfg *config.Config, source string) string {
	t.Helper()
	paths := testPaths(cfg)
	return paths.Processing(paths.Relative(source))
}

func TestRunJobSuccessJournalsAndSkipsAfterRestart(t *testing.T) {
	cfg, q, jrnl, source, final := stage(t, 5)
	enc := newTestEncoder(t, fakeHandBrakeWriting(t, 0))
	processing := processingPathFor(t, cfg, source)
	stop := make(chan struct{})

	// The job as the planner would enqueue it.
	q.Enqueue(source, processing, "movie.mkv", false)
	job := q.Dequeue()
	if job == nil {
		t.Fatal("setup: job did not dequeue")
	}

	// A stale sidecar from an earlier failed attempt of the same file:
	// success must clear it — at the FINAL output path.
	if err := os.MkdirAll(filepath.Dir(final), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(state.SidecarPath(final), &state.FailureRecord{Attempts: 2}); err != nil {
		t.Fatal(err)
	}

	runJob(0, q, enc, cfg, testPaths(cfg), stop, job, inflight.New(), jrnl)

	// Published: the staging file moved to the final path.
	if _, err := os.Stat(final); err != nil {
		t.Fatalf("final output missing after success: %v", err)
	}
	if _, err := os.Stat(processing); !os.IsNotExist(err) {
		t.Errorf("staging copy still present after publish: %v", err)
	}

	// Sidecar cleared next to the final output.
	if _, err := os.Stat(state.SidecarPath(final)); !os.IsNotExist(err) {
		t.Errorf("sidecar survived a successful encode: %v", err)
	}

	// Completion journaled as witnessed with the encode-start
	// fingerprint.
	rec, ok := jrnl.Get(final)
	if !ok {
		t.Fatal("success was not journaled")
	}
	if !rec.Witnessed {
		t.Errorf("journal record is inferred, want witnessed: %+v", rec)
	}
	info, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	if !rec.Matches(source, info.Size(), info.ModTime()) {
		t.Errorf("journal fingerprint does not match the source: %+v", rec)
	}

	// Restart simulation: a fresh queue and a REOPENED journal over the
	// same trees. The stable report must skip, not re-encode.
	jrnl2, err := journal.Open(filepath.Join(cfg.OutputDir, ".history.jsonl"), 100)
	if err != nil {
		t.Fatalf("journal reopen: %v", err)
	}
	q2 := queue.NewQueue()
	planner2 := discovery.New(testPaths(cfg), cfg.MaxAttempts, jrnl2, q2)
	planner2.OnStable(source)
	if job := q2.Dequeue(); job != nil {
		t.Fatalf("after a restart the completed file re-enqueued (attempts=%d) — the skip oracle failed", job.Attempts)
	}
}

func TestRunJobFailureWritesSidecarAtFinalPath(t *testing.T) {
	// maxAttempts = 1: the first failure parks the job, which also keeps
	// runJob out of the retry-backoff sleep.
	cfg, q, jrnl, source, final := stage(t, 1)
	hb := writeScript(t, strings.Join([]string{
		`printf '%s\r' 'Encoding: task 1 of 1, 12.5 %'`,
		`echo 'ERROR: could not read the source'`,
		`exit 3`,
	}, "\n"))
	enc := newTestEncoder(t, hb)
	processing := processingPathFor(t, cfg, source)
	stop := make(chan struct{})

	q.Enqueue(source, processing, "movie.mkv", false)
	job := q.Dequeue()

	runJob(0, q, enc, cfg, testPaths(cfg), stop, job, inflight.New(), jrnl)

	if !q.IsParked(source) {
		t.Fatal("job not parked after spending its attempt budget")
	}

	// The sidecar lands next to the FINAL output — never the staging
	// copy (ADR 0001 documented that exact drift).
	rec, err := state.Load(state.SidecarPath(final))
	if err != nil {
		t.Fatalf("no sidecar at the final output path: %v", err)
	}
	if rec.Attempts != 1 {
		t.Errorf("sidecar attempts = %d, want 1", rec.Attempts)
	}
	if rec.SourcePath != source {
		t.Errorf("sidecar source_path = %q, want %q", rec.SourcePath, source)
	}
	if !strings.Contains(rec.LastError, "could not read the source") {
		t.Errorf("sidecar last_error lost the excerpt: %q", rec.LastError)
	}
	if rec.LastFailed == "" {
		t.Error("sidecar last_failed not stamped")
	}

	// Restart simulation: the sidecar must restore the job as parked
	// with its attempt budget.
	q2 := queue.NewQueue()
	planner2 := discovery.New(testPaths(cfg), cfg.MaxAttempts, jrnl, q2)
	planner2.OnStable(source)
	if !q2.IsParked(source) {
		t.Fatal("sidecar did not restore the job as parked after a restart")
	}
	if job := q2.Dequeue(); job != nil {
		t.Fatalf("parked job re-enqueued after restart: %+v", job)
	}
}

func TestRunJobSourceChangeCancelWritesNoSidecar(t *testing.T) {
	cfg, q, jrnl, source, final := stage(t, 5)
	enc := newTestEncoder(t, fakeHandBrakeHanging(t))
	processing := processingPathFor(t, cfg, source)
	stop := make(chan struct{})
	tracker := inflight.New()

	q.Enqueue(source, processing, "movie.mkv", false)
	job := q.Dequeue()

	done := make(chan struct{})
	go func() {
		runJob(0, q, enc, cfg, testPaths(cfg), stop, job, tracker, jrnl)
		close(done)
	}()

	// Wait for the encode to register, then stop it as onChange would
	// for a source-file change (Sonarr upgrade mid-encode).
	deadline := time.Now().Add(10 * time.Second)
	registered := false
	for time.Now().Before(deadline) {
		if _, ok := tracker.Get(source); ok {
			registered = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !registered {
		t.Fatal("encode never registered as in-flight")
	}
	if !tracker.Stop(source) {
		t.Fatal("tracker.Stop reported no running encode")
	}

	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("runJob did not return after the cancel signal")
	}

	// A cancellation is not a failure (README): no sidecar at either
	// path, no journal entry, and the partial staging output is gone.
	if _, err := os.Stat(state.SidecarPath(final)); !os.IsNotExist(err) {
		t.Errorf("cancel wrote a failure sidecar: %v", err)
	}
	if _, err := os.Stat(state.SidecarPath(processing)); !os.IsNotExist(err) {
		t.Errorf("cancel wrote a sidecar at the staging path: %v", err)
	}
	if _, ok := jrnl.Get(final); ok {
		t.Error("cancel journaled a completion")
	}
	if _, err := os.Stat(processing); !os.IsNotExist(err) {
		t.Errorf("partial staging output survived the cancel: %v", err)
	}
}

func TestRunJobOperatorCancelParksWithAttemptsPreserved(t *testing.T) {
	cfg, q, jrnl, source, final := stage(t, 5)
	enc := newTestEncoder(t, fakeHandBrakeHanging(t))
	processing := processingPathFor(t, cfg, source)
	stop := make(chan struct{})
	tracker := inflight.New()

	// A partially-spent history: two failures before this run, so that
	// "attempts preserved" is observable — a cancel must neither spend
	// nor reset the budget (GLOSSARY: Cancel).
	q.RestoreFailed(source, processing, "movie.mkv", 2, "earlier failure", cfg.MaxAttempts)
	job := q.Dequeue()

	done := make(chan struct{})
	go func() {
		runJob(0, q, enc, cfg, testPaths(cfg), stop, job, tracker, jrnl)
		close(done)
	}()

	deadline := time.Now().Add(10 * time.Second)
	registered := false
	for time.Now().Before(deadline) {
		if _, ok := tracker.Get(source); ok {
			registered = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !registered {
		t.Fatal("encode never registered as in-flight")
	}
	if !tracker.Cancel(source) {
		t.Fatal("tracker.Cancel reported no running encode")
	}

	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("runJob did not return after the operator cancel")
	}

	// Parked with the budget preserved — not incremented, not reset.
	if !q.IsParked(source) {
		t.Fatal("operator cancel did not park the job")
	}
	_, parked := q.Snapshot()
	if len(parked) != 1 || parked[0].Attempts != 2 {
		t.Fatalf("parked snapshot = %+v, want attempts preserved at 2", parked)
	}
	if parked[0].LastError != "cancelled by operator" {
		t.Errorf("LastError = %q, want the cancel reason", parked[0].LastError)
	}

	// The parked state is durable: the sidecar carries the budget, so a
	// restart restores it (spent → parked, partial → retrying).
	rec, err := state.Load(state.SidecarPath(final))
	if err != nil {
		t.Fatalf("no sidecar after an operator cancel: %v", err)
	}
	if rec.Attempts != 2 {
		t.Errorf("sidecar attempts = %d, want the preserved budget (2)", rec.Attempts)
	}

	// Not a completion: no journal entry, no partial output left behind.
	if _, ok := jrnl.Get(final); ok {
		t.Error("cancel journaled a completion")
	}
	if _, err := os.Stat(processing); !os.IsNotExist(err) {
		t.Errorf("partial staging output survived the cancel: %v", err)
	}

	// Re-armable: the dashboard's re-arm gives the job a fresh budget.
	if !q.Rearm(source) {
		t.Fatal("cancelled job is not re-armable")
	}
	if job := q.Dequeue(); job == nil {
		t.Fatal("re-armed job did not dequeue")
	}
}

func TestRunJobSuccessJournalsEncodeDuration(t *testing.T) {
	cfg, q, jrnl, source, final := stage(t, 5)
	// A fake that runs ~200ms so the stamped duration is observably
	// above zero (the standard fakes finish in under a millisecond).
	hb := writeScript(t, strings.Join([]string{
		`out=""; prev=""`,
		`for a in "$@"; do`,
		`  if [ "$prev" = "-o" ]; then out="$a"; fi`,
		`  prev="$a"`,
		`done`,
		`printf '%s\r' 'Encoding: task 1 of 1, 50.00 % (x fps)'`,
		`sleep 0.2`,
		`if [ -n "$out" ]; then : > "$out"; fi`,
		`echo 'libhb: work result = 0'`,
		`exit 0`,
	}, "\n"))
	enc := newTestEncoder(t, hb)
	processing := processingPathFor(t, cfg, source)
	stop := make(chan struct{})

	q.Enqueue(source, processing, "movie.mkv", false)
	job := q.Dequeue()

	runJob(0, q, enc, cfg, testPaths(cfg), stop, job, inflight.New(), jrnl)

	rec, ok := jrnl.Get(final)
	if !ok {
		t.Fatal("success was not journaled")
	}
	if rec.DurationMs < 150 {
		t.Errorf("DurationMs = %d, want >= 150 from the sleeping fake", rec.DurationMs)
	}
}

// The image's baked preset path and cmd/watcher's builtinPresetFile
// constant are one contract living in two files — the historic
// disease (ADR 0001). This pins the Dockerfile's COPY against the
// constant so an edit to either cannot silently orphan the fallback.
func TestBuiltinPresetPathMatchesDockerfile(t *testing.T) {
	dockerfile, err := os.ReadFile(filepath.Join("..", "..", "..", "Dockerfile"))
	if err != nil {
		t.Fatalf("reading Dockerfile: %v", err)
	}
	want := "COPY default-preset.json " + builtinPresetFile
	if !strings.Contains(string(dockerfile), want) {
		t.Errorf("Dockerfile does not bake the preset at %s — builtinPresetFile and the COPY have drifted; want a line %q", builtinPresetFile, want)
	}
	// The COPY's source must really ship at the repo root, or the
	// image build breaks (or worse, copies some other file).
	if _, err := os.Stat(filepath.Join("..", "..", "..", "default-preset.json")); err != nil {
		t.Errorf("the preset the Dockerfile COPYs is missing from the repo root: %v", err)
	}
}

// resolvePresetFile's fallback fires only on absence: a mounted file
// is authoritative, a deployment with no preset file gets the
// image's built-in default, and a missing-everywhere configuration
// stays missing so the startup gate can refuse with the configured
// path. (The exists-but-unreadable case stays authoritative too —
// the ErrNotExist check in resolvePresetFile — but constructing a
// reliably unreadable file cross-platform is not worth the flake.)
func TestResolvePresetFileFallbackOnlyOnAbsence(t *testing.T) {
	dir := t.TempDir()
	mounted := filepath.Join(dir, "mounted.json")
	if err := os.WriteFile(mounted, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	builtin := filepath.Join(dir, "builtin.json")
	if err := os.WriteFile(builtin, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	absent := filepath.Join(dir, "absent.json")

	if got := resolvePresetFile(mounted, builtin); got != mounted {
		t.Errorf("a mounted preset file is authoritative: got %q, want %q", got, mounted)
	}
	if got := resolvePresetFile(absent, builtin); got != builtin {
		t.Errorf("an absent configured file falls back to the built-in: got %q, want %q", got, builtin)
	}
	if got := resolvePresetFile(absent, filepath.Join(dir, "also-absent.json")); got != absent {
		t.Errorf("with nothing mounted the configured path must survive so the gate refuses naming it: got %q, want %q", got, absent)
	}
}

// The worker publishes through the mapping (ADR 0010): a job for
// input/movies/Night.mkv stages under .processing/Movies/, publishes
// atomically to output/Movies/Night.m4v, journals the completion at
// the mapped key, and clears a stale failure sidecar next to the
// MAPPED final path — never the mirror.
func TestRunJobMappedOutputPublishesToRewrittenTree(t *testing.T) {
	input, output := t.TempDir(), t.TempDir()
	cfg := &config.Config{
		InputDir:     input,
		OutputDir:    output,
		MaxAttempts:  5,
		StabilitySec: 1,
	}
	jrnl, err := journal.Open(filepath.Join(output, ".history.jsonl"), 100)
	if err != nil {
		t.Fatalf("journal.Open: %v", err)
	}

	source := filepath.Join(input, "movies", "Night.mkv")
	if err := os.MkdirAll(filepath.Dir(source), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("fake media"), 0o644); err != nil {
		t.Fatal(err)
	}

	paths := testPaths(cfg)
	// "Film Library/" — a replacement that differs from the input
	// segment by more than case, so the mirror-absence check below is
	// honest on case-insensitive filesystems (macOS dev boxes) too.
	m, err := discovery.NewOutputMapping([]config.OutputMappingSpec{
		{Match: "^movies/", Replace: "Film Library/"},
	}, []string{"the"})
	if err != nil {
		t.Fatalf("NewOutputMapping: %v", err)
	}
	paths.SetMapping(m)

	mappedFinal := filepath.Join(output, "Film Library", "Night.m4v")
	mappedStaging := filepath.Join(output, ".processing", "Film Library", "Night.m4v")

	// A stale sidecar from an earlier failed attempt: success must
	// clear it at the MAPPED final path.
	if err := os.MkdirAll(filepath.Dir(mappedFinal), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(state.SidecarPath(mappedFinal), &state.FailureRecord{Attempts: 2}); err != nil {
		t.Fatal(err)
	}

	enc := newTestEncoder(t, fakeHandBrakeWriting(t, 0))
	stop := make(chan struct{})
	q := queue.NewQueue()
	q.Enqueue(source, paths.Processing(paths.Relative(source)), "movies/Night.mkv", false)
	job := q.Dequeue()
	if job == nil {
		t.Fatal("setup: job did not dequeue")
	}

	runJob(0, q, enc, cfg, paths, stop, job, inflight.New(), jrnl)

	if _, err := os.Stat(mappedFinal); err != nil {
		t.Fatalf("mapped output missing after success: %v", err)
	}
	if _, err := os.Stat(mappedStaging); !os.IsNotExist(err) {
		t.Errorf("staging copy still present after publish: %v", err)
	}
	if _, err := os.Stat(filepath.Join(output, "movies", "Night.m4v")); !os.IsNotExist(err) {
		t.Error("the output also landed at the unmapped mirror — the rule was bypassed")
	}
	if _, err := os.Stat(state.SidecarPath(mappedFinal)); !os.IsNotExist(err) {
		t.Errorf("sidecar survived a successful encode at the mapped path: %v", err)
	}
	rec, ok := jrnl.Get(mappedFinal)
	if !ok {
		t.Fatal("success was not journaled at the mapped key")
	}
	if !rec.Witnessed {
		t.Errorf("journal record is inferred, want witnessed: %+v", rec)
	}
	if rec.SourcePath != source {
		t.Errorf("journal SourcePath = %q, want the source", rec.SourcePath)
	}
}

// adoptWorkRoot (ADR 0011): the startup that first sees a work root
// migrates the legacy state out of the output tree — sidecars through
// state's own Load/Save (parent dirs created, the nested-sidecar
// lesson), the journal and the census marker whole, the staging
// partials tree-shaped — copy-by-content then remove, never a
// rename, because the work root may be its own mount.
func TestAdoptWorkRootMovesLegacyState(t *testing.T) {
	output, work := t.TempDir(), t.TempDir()

	// Legacy sidecar next to a nested output, carrying a HELD flag —
	// the load-bearing durability an adoption must not drop.
	nested := filepath.Join(output, "Movies", "Night.m4v")
	if err := os.MkdirAll(filepath.Dir(nested), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(state.SidecarPath(nested), &state.FailureRecord{
		SourcePath: "/input/movies/Night.mkv",
		Attempts:   1,
		LastError:  "held by operator",
		Held:       true,
	}); err != nil {
		t.Fatal(err)
	}
	// A legacy journal and census marker at the output root.
	if err := os.WriteFile(filepath.Join(output, ".history.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(output, ".startup-skip.done"), []byte("2026-12-06\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A stale staging partial.
	if err := os.MkdirAll(filepath.Join(output, ".processing", "Movies"), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(output, ".processing", "Movies", "Night.m4v"), []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A stale heartbeat from the pre-relocation loop.
	if err := os.WriteFile(filepath.Join(output, ".heartbeat"), []byte("2026-12-06T00:00:00Z"), 0o644); err != nil {
		t.Fatal(err)
	}

	adoptWorkRoot(output, work)

	// The held sidecar survived the move, contents intact.
	rec, err := state.Load(filepath.Join(work, "Movies", "Night.m4v.failed"))
	if err != nil || !rec.Held || rec.Attempts != 1 {
		t.Fatalf("held sidecar after adoption = %+v err=%v, want Held with attempts=1 at the work root", rec, err)
	}
	if _, err := os.Stat(state.SidecarPath(nested)); !os.IsNotExist(err) {
		t.Errorf("legacy sidecar left in the output tree: %v", err)
	}
	// Journal and marker moved; staging partial moved tree-shaped.
	for _, p := range []string{
		filepath.Join(work, ".history.jsonl"),
		filepath.Join(work, ".startup-skip.done"),
		filepath.Join(work, ".processing", "Movies", "Night.m4v"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("missing after adoption: %s: %v", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(output, ".history.jsonl")); !os.IsNotExist(err) {
		t.Errorf("legacy journal left in the output tree: %v", err)
	}
	// The heartbeat is removed, not moved: it is transient, and the
	// poller writes a fresh one at the work root.
	if _, err := os.Stat(filepath.Join(output, ".heartbeat")); !os.IsNotExist(err) {
		t.Errorf("stale heartbeat left in the output tree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".heartbeat")); !os.IsNotExist(err) {
		t.Errorf("adoption must not fabricate a heartbeat — the poller owns it: %v", err)
	}

	// Idempotent: a second adoption finds nothing and breaks nothing.
	adoptWorkRoot(output, work)
	rec, err = state.Load(filepath.Join(work, "Movies", "Night.m4v.failed"))
	if err != nil || !rec.Held {
		t.Fatalf("second adoption disturbed the work root: %+v err=%v", rec, err)
	}
}

// A work root nested inside the output tree is legal, and the
// migration must skip it — re-rooting the work tree onto itself
// would double paths.
func TestAdoptWorkRootSkipsNestedWorkRoot(t *testing.T) {
	output := t.TempDir()
	work := filepath.Join(output, ".work")
	if err := os.MkdirAll(work, 0o775); err != nil {
		t.Fatal(err)
	}
	// A sidecar already living under the work root: must stay put.
	inside := filepath.Join(work, "Movies", "Night.m4v.failed")
	if err := os.MkdirAll(filepath.Dir(inside), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(inside, &state.FailureRecord{Attempts: 1, LastError: "boom"}); err != nil {
		t.Fatal(err)
	}
	// A legacy sidecar OUTSIDE the work root still moves.
	legacy := filepath.Join(output, "Movies", "Day.m4v")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(state.SidecarPath(legacy), &state.FailureRecord{Attempts: 2, LastError: "old"}); err != nil {
		t.Fatal(err)
	}

	adoptWorkRoot(output, work)

	rec, err := state.Load(inside)
	if err != nil || rec.LastError != "boom" {
		t.Fatalf("the work root's own sidecar was disturbed: %+v err=%v", rec, err)
	}
	if _, err := os.Stat(filepath.Join(work, "Movies", "Night.m4v.failed.failed")); !os.IsNotExist(err) {
		t.Error("the migration doubled a work-root path onto itself")
	}
	moved, err := state.Load(filepath.Join(work, "Movies", "Day.m4v.failed"))
	if err != nil || moved.Attempts != 2 {
		t.Fatalf("legacy sidecar outside the work root did not move: %+v err=%v", moved, err)
	}
}

// A present work-side state file is authoritative: the legacy one
// stays where it is rather than overwriting state the deployment
// already wrote under relocation.
func TestAdoptWorkRootKeepsExistingWorkJournal(t *testing.T) {
	output, work := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(work, ".history.jsonl"), []byte("work-side\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(output, ".history.jsonl"), []byte("legacy\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	adoptWorkRoot(output, work)

	data, err := os.ReadFile(filepath.Join(work, ".history.jsonl"))
	if err != nil || string(data) != "work-side\n" {
		t.Fatalf("the work-side journal was overwritten: %q err=%v", data, err)
	}
}

// runJob's failure budget lands at the work root (ADR 0011) — never
// next to the output — and restores from there.
func TestRunJobFailureSidecarAtWorkRoot(t *testing.T) {
	input, output, work := t.TempDir(), t.TempDir(), t.TempDir()
	cfg := &config.Config{InputDir: input, OutputDir: output, MaxAttempts: 5, StabilitySec: 1}
	jrnl, err := journal.Open(filepath.Join(work, ".history.jsonl"), 100)
	if err != nil {
		t.Fatalf("journal.Open: %v", err)
	}
	source := filepath.Join(input, "movie.mkv")
	if err := os.WriteFile(source, []byte("fake media"), 0o644); err != nil {
		t.Fatal(err)
	}

	paths := discovery.NewPaths(input, output, filepath.Join(work, ".processing"))
	paths.SetWorkRoot(work)

	// exit 3 (a failure — exit 1 is the skip contract), as the
	// existing failure test uses.
	hb := writeScript(t, strings.Join([]string{
		`printf '%s\r' 'Encoding: task 1 of 1, 12.5 %'`,
		`echo 'ERROR: could not read the source'`,
		`exit 3`,
	}, "\n"))
	enc := newTestEncoder(t, hb)
	stop := make(chan struct{})
	q := queue.NewQueue()
	q.Enqueue(source, paths.Processing("movie.mkv"), "movie.mkv", false)
	job := q.Dequeue()
	if job == nil {
		t.Fatal("setup: job did not dequeue")
	}

	runJob(0, q, enc, cfg, paths, stop, job, inflight.New(), jrnl)

	workSidecar := filepath.Join(work, "movie.m4v.failed")
	rec, err := state.Load(workSidecar)
	if err != nil {
		t.Fatalf("no failure sidecar at the work root: %v", err)
	}
	if rec.Attempts != 1 {
		t.Errorf("sidecar attempts = %d, want 1", rec.Attempts)
	}
	if _, err := os.Stat(filepath.Join(output, "movie.m4v.failed")); !os.IsNotExist(err) {
		t.Errorf("the failure sidecar landed next to the output despite the work root: %v", err)
	}
}

// The soak's finding: adoption moved every partial out but left the
// drained legacy tree behind as an empty directory skeleton — the
// top-level os.Remove fails ENOTEMPTY whenever the tree had
// subdirectories. The whole legacy .processing tree must be gone.
func TestAdoptWorkRootRemovesDrainedStagingSkeleton(t *testing.T) {
	output, work := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(output, ".processing", "Show"), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(output, ".processing", "Show", "S01E01.m4v"), []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}

	adoptWorkRoot(output, work)

	if _, err := os.Stat(filepath.Join(work, ".processing", "Show", "S01E01.m4v")); err != nil {
		t.Fatalf("the partial did not move: %v", err)
	}
	if _, err := os.Stat(filepath.Join(output, ".processing")); !os.IsNotExist(err) {
		t.Errorf("the drained legacy staging tree survived as an empty skeleton: %v", err)
	}
}

// TestDockerfileDeclaresNoEnv pins the image's env layer to
// EMPTY (ADR 0014): the watcher binary owns every default —
// INPUT_DIR, OUTPUT_DIR, the hardcoded /config — and the image
// declaring any knob's env form would put a deprecated value into
// every deployment. PR #52 caught the image tripping its own
// deprecation warnings (ten per startup); ADR 0014 finishes the
// class instead of trimming it: no ENV declarations, period.
func TestDockerfileDeclaresNoEnv(t *testing.T) {
	dockerfile, err := os.ReadFile(filepath.Join("..", "..", "..", "Dockerfile"))
	if err != nil {
		t.Fatalf("reading Dockerfile: %v", err)
	}

	for _, line := range strings.Split(string(dockerfile), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "ENV ") {
			t.Errorf("the Dockerfile declares an ENV block (%q) — the watcher binary owns every default; an env form here is a deprecated value baked into every deployment", trimmed)
		}
	}
}

// The refusal gate (ADR 0014): a phantom input directory is a
// broken deployment. The v1.3.0 soak's watcher ran a whole session
// "healthy" against a path that did not exist — the gate turns that
// invisible zombie into a visible, named refusal.
func TestValidateInputDir(t *testing.T) {
	if err := validateInputDir(t.TempDir()); err != nil {
		t.Errorf("an existing directory must pass: %v", err)
	}
	if err := validateInputDir(filepath.Join(t.TempDir(), "phantom")); err == nil {
		t.Error("a nonexistent input must be refused")
	}
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := validateInputDir(file); err == nil {
		t.Error("an input path that is a file must be refused")
	}
}

// publish's cross-device fallback, tested at the piece level: the
// real EXDEV only fires on a multi-mount deployment (the operator's
// production soak is that path's gate — the same limitation ADR
// 0011's migration carried), so the copy-then-rename is pinned
// directly and the EXDEV classification is pinned on its own.
func TestPublishCrossDevicePieces(t *testing.T) {
	t.Run("isCrossDevice classifies EXDEV and nothing else", func(t *testing.T) {
		exdev := &os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.EXDEV}
		if !isCrossDevice(exdev) {
			t.Error("EXDEV must classify as cross-device")
		}
		if isCrossDevice(nil) {
			t.Error("nil is not cross-device")
		}
		enoent := &os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.ENOENT}
		if isCrossDevice(enoent) {
			t.Error("a same-device rename failure must NOT trigger the fallback")
		}
	})

	t.Run("publishCrossDevice lands the file atomically-shaped", func(t *testing.T) {
		dir := t.TempDir()
		staging := filepath.Join(dir, "staging.m4v")
		final := filepath.Join(dir, "out", "final.m4v")
		// publish's contract: the destination directory exists (its
		// MkdirAll ran) before the cross-device fallback fires.
		if err := os.MkdirAll(filepath.Dir(final), 0o775); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(staging, []byte("encoded bytes"), 0o644); err != nil {
			t.Fatal(err)
		}
		// An explicit chmod beats the process umask, so the
		// preservation claim is deterministic.
		if err := os.Chmod(staging, 0o664); err != nil {
			t.Fatal(err)
		}

		if err := publishCrossDevice(staging, final); err != nil {
			t.Fatalf("publishCrossDevice: %v", err)
		}
		data, err := os.ReadFile(final)
		if err != nil || string(data) != "encoded bytes" {
			t.Fatalf("final = %q err=%v, want the copied content", data, err)
		}
		info, err := os.Stat(final)
		if err != nil || info.Mode().Perm() != 0o664 {
			t.Errorf("final mode = %v, want the source's 0664 (the umask-002 contract rides on it): err=%v", info, err)
		}
		if _, err := os.Stat(staging); !os.IsNotExist(err) {
			t.Errorf("staging copy survived the move: %v", err)
		}
		if _, err := os.Stat(final + ".publishing"); !os.IsNotExist(err) {
			t.Errorf("the publish temp survived the landing rename: %v", err)
		}
	})

	t.Run("publish creates the destination directory", func(t *testing.T) {
		dir := t.TempDir()
		staging := filepath.Join(dir, "staging.m4v")
		final := filepath.Join(dir, "deep", "nested", "final.m4v")
		if err := os.WriteFile(staging, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := publish(staging, final); err != nil {
			t.Fatalf("publish (same-device path): %v", err)
		}
		if _, err := os.Stat(final); err != nil {
			t.Fatalf("final missing: %v", err)
		}
	})
}

// The honesty fix (issue #58's second half): when publishing fails,
// the job is a FAILURE — attempts burn, the sidecar records the
// reason, the partial goes away, and above all the journal records
// nothing. The first cut journaled completions whose outputs never
// landed, leaving the skip oracle blind and every restart
// re-encoding the batch. A final path whose parent is a file makes
// MkdirAll fail deterministically on every platform.
func TestRunJobPublishFailureIsHonestFailure(t *testing.T) {
	cfg, q, jrnl, source, _ := stage(t, 1)
	// runJob derives the final path from the job's RelativePath, so
	// the blockage must sit on THAT path: make the derived final
	// exist as a DIRECTORY, so publish's MkdirAll succeeds but the
	// landing rename fails — a same-device, non-EXDEV failure, with
	// a sidecar path that remains writable beside it.
	rel := "blocked/movie.mkv"
	final := discovery.FinalOutputPath(cfg.OutputDir, rel)
	if err := os.MkdirAll(final, 0o775); err != nil {
		t.Fatal(err)
	}
	processing := filepath.Join(cfg.OutputDir, ".processing", "blocked", "movie.m4v")

	enc := newTestEncoder(t, fakeHandBrakeWriting(t, 0))
	stop := make(chan struct{})
	q.Enqueue(source, processing, rel, false)
	job := q.Dequeue()
	if job == nil {
		t.Fatal("setup: job did not dequeue")
	}

	runJob(0, q, enc, cfg, testPaths(cfg), stop, job, inflight.New(), jrnl)

	if !q.IsParked(source) {
		t.Fatal("a publish failure with maxAttempts=1 must park the job")
	}
	if _, err := os.Stat(processing); !os.IsNotExist(err) {
		t.Errorf("the partial survived a failed publish: %v", err)
	}
	sidecar := state.SidecarPath(final)
	rec, err := state.Load(sidecar)
	if err != nil {
		t.Fatalf("no failure sidecar for the publish failure: %v", err)
	}
	if rec.Attempts != 1 || rec.LastError == "" || !strings.Contains(rec.LastError, "publish failed") {
		t.Errorf("sidecar = %+v, want attempts=1 and the publish-failure reason", rec)
	}
	if recOut, ok := jrnl.Get(final); ok {
		t.Fatalf("the journal vouched an output that never landed: %+v", recOut)
	}
}

// ADR 0017 end-to-end: a successful encode's completion record
// carries the business logic it ran under — the Selection's
// per-track reasons and the exact invocation — read back from the
// journal exactly as the Details modal will read it.
func TestRunJobCompletionCarriesSelectionAndArgs(t *testing.T) {
	cfg, q, jrnl, source, final := stage(t, 5)
	enc := newTestEncoder(t, fakeHandBrakeWriting(t, 0))
	processing := processingPathFor(t, cfg, source)
	stop := make(chan struct{})

	q.Enqueue(source, processing, "movie.mkv", false)
	job := q.Dequeue()
	if job == nil {
		t.Fatal("setup: job did not dequeue")
	}

	runJob(0, q, enc, cfg, testPaths(cfg), stop, job, inflight.New(), jrnl)

	rec, ok := jrnl.Get(final)
	if !ok {
		t.Fatal("no completion record")
	}
	if rec.Selection == nil {
		t.Fatal("the selection did not ride the completion record")
	}
	// The fake ffprobe serves the case_01 fixture: English audio
	// with a forced-disposition subtitle — the golden Selection.
	if rec.Selection.AudioReason != selection.ReasonEnglishAudio {
		t.Errorf("audio reason = %q, want the English-audio pick", rec.Selection.AudioReason)
	}
	if rec.Selection.SubtitleMode != selection.ModeForced {
		t.Errorf("subtitle mode = %q, want the forced pick", rec.Selection.SubtitleMode)
	}
	if len(rec.CLIArgs) == 0 {
		t.Fatal("the exact invocation did not ride the completion record")
	}
	// The args ARE the parameters: the rendered invocation matches
	// what the encoder would build for the same decision.
	joined := strings.Join(rec.CLIArgs, " ")
	if !strings.Contains(joined, "movie.m4v") || !strings.Contains(joined, "--audio") {
		t.Errorf("the recorded invocation does not look like the encode's command line: %s", joined)
	}
}
