package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"handbrake-batch/watcher/internal/config"
	"handbrake-batch/watcher/internal/discovery"
	"handbrake-batch/watcher/internal/encode"
	"handbrake-batch/watcher/internal/inflight"
	"handbrake-batch/watcher/internal/journal"
	"handbrake-batch/watcher/internal/queue"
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
	})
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
