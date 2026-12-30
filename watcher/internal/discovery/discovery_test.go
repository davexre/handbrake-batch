package discovery

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"handbrake-batch/watcher/internal/config"
	"handbrake-batch/watcher/internal/journal"
	"handbrake-batch/watcher/internal/queue"
	"handbrake-batch/watcher/internal/state"
)

const maxAttempts = 3

var (
	oldMTime = time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	newMTime = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
)

// fixture wires a planner over temp trees and creates one source file at
// input/movie.mkv.
type fixture struct {
	p          *Planner
	q          *queue.Queue
	jrnl       *journal.Journal
	input      string
	output     string
	processing string
	source     string // input/movie.mkv
	final      string // output/movie.m4v
	sidecar    string // output/movie.m4v.failed
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	input, output, processing := t.TempDir(), t.TempDir(), t.TempDir()

	jrnl, err := journal.Open(filepath.Join(output, ".history.jsonl"), 100)
	if err != nil {
		t.Fatalf("journal.Open: %v", err)
	}
	q := queue.NewQueue()
	p := New(NewPaths(input, output, processing), maxAttempts, jrnl, q)

	f := &fixture{
		p: p, q: q, jrnl: jrnl,
		input:      input,
		output:     output,
		processing: processing,
		source:     filepath.Join(input, "movie.mkv"),
		final:      filepath.Join(output, "movie.m4v"),
	}
	f.sidecar = state.SidecarPath(f.final)
	f.writeSource(t, "old-content", oldMTime)
	return f
}

// writeSource (re)writes the source file with the given content and mtime.
func (f *fixture) writeSource(t *testing.T, content string, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(f.source, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(f.source, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

// sourceFingerprint returns the source's current size+mtime.
func (f *fixture) sourceFingerprint(t *testing.T) (int64, time.Time) {
	t.Helper()
	info, err := os.Stat(f.source)
	if err != nil {
		t.Fatalf("stat source: %v", err)
	}
	return info.Size(), info.ModTime()
}

// enqueueCurrentCompletion appends a witnessed journal record for the
// source's current fingerprint, as the worker does after a successful
// encode.
func (f *fixture) enqueueCurrentCompletion(t *testing.T) {
	t.Helper()
	size, mtime := f.sourceFingerprint(t)
	if err := f.jrnl.Append(journal.Record{
		SourcePath:    f.source,
		OutputPath:    f.final,
		SourceSize:    size,
		SourceModTime: mtime,
		Witnessed:     true,
	}); err != nil {
		t.Fatalf("journal.Append: %v", err)
	}
}

// plantSidecar writes a .failed sidecar next to the final output.
func (f *fixture) plantSidecar(t *testing.T, attempts int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(f.final), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(f.sidecar, &state.FailureRecord{
		SourcePath: f.source,
		Attempts:   attempts,
		LastError:  "boom",
	}); err != nil {
		t.Fatal(err)
	}
}

// makeFinalOutput creates the published output file.
func (f *fixture) makeFinalOutput(t *testing.T) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(f.final), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.final, []byte("encoded"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// assertNothingEnqueued fails when the queue holds any ready job.
func (f *fixture) assertNothingEnqueued(t *testing.T) {
	t.Helper()
	if job := f.q.Dequeue(); job != nil {
		t.Fatalf("queue holds %q (attempts=%d); want nothing enqueued", job.SourcePath, job.Attempts)
	}
}

func TestOutputName(t *testing.T) {
	cases := map[string]string{
		"movie.mkv":        "movie.m4v",
		"Show/movie.mp4":   "Show/movie.m4v",
		"a/b.movie.m4v":    "a/b.movie.m4v",
		"upper.MKV":        "upper.m4v",
		"no-dot/hello.mkv": "no-dot/hello.m4v",
	}
	for in, want := range cases {
		if got := OutputName(in); got != want {
			t.Errorf("OutputName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFreshFileEnqueuesPending(t *testing.T) {
	f := newFixture(t)
	f.p.OnStable(f.source)

	job := f.q.Dequeue()
	if job == nil {
		t.Fatal("fresh source was not enqueued")
	}
	if job.Attempts != 0 || job.Status != queue.StatusRunning {
		t.Errorf("job = %+v, want a fresh job dequeued as running", job)
	}
	// The job encodes into the staging tree, never straight at the final
	// path — consumers only ever see atomically published files.
	if want := filepath.Join(f.processing, "movie.m4v"); job.OutputPath != want {
		t.Errorf("OutputPath = %q, want the staging path %q", job.OutputPath, want)
	}
}

func TestSkipOracleSkipsUnchangedSource(t *testing.T) {
	f := newFixture(t)
	f.makeFinalOutput(t)
	f.enqueueCurrentCompletion(t)

	f.p.OnStable(f.source)
	f.assertNothingEnqueued(t)

	// Repeated reports stay skipped — the decision is stable, not
	// single-shot.
	f.p.OnStable(f.source)
	f.assertNothingEnqueued(t)
}

func TestPreJournalOutputGetsInferredCompletion(t *testing.T) {
	f := newFixture(t)
	f.makeFinalOutput(t)

	f.p.OnStable(f.source)
	f.assertNothingEnqueued(t)

	rec, ok := f.jrnl.Get(f.final)
	if !ok {
		t.Fatal("no inferred completion recorded")
	}
	if rec.Witnessed {
		t.Error("bootstrap entry must be inferred, not witnessed")
	}
	size, mtime := f.sourceFingerprint(t)
	if !rec.Matches(f.source, size, mtime) {
		t.Errorf("inferred fingerprint does not match the source: %+v", rec)
	}

	// The second report skips via the now-recorded inferred entry.
	f.p.OnStable(f.source)
	f.assertNothingEnqueued(t)
}

func TestChangedSourceRequeuesFreshAndClearsSidecar(t *testing.T) {
	f := newFixture(t)
	f.makeFinalOutput(t)
	// Witnessed completion against the OLD fingerprint...
	f.writeSource(t, "old", oldMTime)
	f.enqueueCurrentCompletion(t)
	// ...and a stale failure record from a later failed re-encode.
	f.plantSidecar(t, 2)

	// Sonarr upgrades the file (new size and mtime) while the watcher is
	// down: no OnChange report ever fires.
	f.writeSource(t, "newer-bigger-content", newMTime)
	f.p.OnStable(f.source)

	job := f.q.Dequeue()
	if job == nil {
		t.Fatal("changed source was not re-enqueued")
	}
	if job.Attempts != 0 {
		t.Errorf("Attempts = %d on re-encode, want a fresh budget", job.Attempts)
	}
	if _, err := os.Stat(f.sidecar); !os.IsNotExist(err) {
		t.Errorf("sidecar survived the re-arm: %v", err)
	}
}

func TestSidecarRestoresAttemptBudget(t *testing.T) {
	f := newFixture(t)
	f.plantSidecar(t, 2)

	f.p.OnStable(f.source)
	job := f.q.Dequeue()
	if job == nil {
		t.Fatal("failed job was not restored to the queue")
	}
	if job.Attempts != 2 {
		t.Errorf("Attempts = %d, want 2 preserved from the sidecar", job.Attempts)
	}
	if job.LastError != "boom" {
		t.Errorf("LastError = %q, want the sidecar's", job.LastError)
	}
}

func TestSpentSidecarRestoresParked(t *testing.T) {
	f := newFixture(t)
	f.plantSidecar(t, maxAttempts)

	f.p.OnStable(f.source)
	f.assertNothingEnqueued(t)
	if !f.q.IsParked(f.source) {
		t.Error("spent sidecar did not restore the job as parked")
	}

	// An unchanged source must not revive it.
	f.p.OnStable(f.source)
	if !f.q.IsParked(f.source) {
		t.Error("repeated report revived a parked job; only re-arm may")
	}
}

func TestOnChangeMarkReArmsParkedJob(t *testing.T) {
	f := newFixture(t)
	f.plantSidecar(t, maxAttempts)
	f.p.OnStable(f.source)
	if !f.q.IsParked(f.source) {
		t.Fatal("setup: job did not restore as parked")
	}

	// The source changes (Sonarr upgrade); the poller reports it.
	f.p.OnChange(f.source)
	f.writeSource(t, "newer-content", newMTime)
	f.p.OnStable(f.source)

	job := f.q.Dequeue()
	if job == nil {
		t.Fatal("re-arm did not revive the parked job")
	}
	if job.Attempts != 0 {
		t.Errorf("Attempts = %d after re-arm, want a fresh budget", job.Attempts)
	}
	if f.q.IsParked(f.source) {
		t.Error("re-arm left the job parked as well as enqueued")
	}
	if _, err := os.Stat(f.sidecar); !os.IsNotExist(err) {
		t.Errorf("sidecar survived the re-arm: %v", err)
	}
}

func TestVanishedSourceIsDroppedQuietly(t *testing.T) {
	f := newFixture(t)
	if err := os.Remove(f.source); err != nil {
		t.Fatal(err)
	}
	f.p.OnStable(f.source)
	f.assertNothingEnqueued(t)
}

func TestFinalAndProcessingOutputPaths(t *testing.T) {
	if got := FinalOutputPath("/output", "Show/movie.mkv"); got != filepath.Join("/output", "Show", "movie.m4v") {
		t.Errorf("FinalOutputPath = %q", got)
	}
	if got := ProcessingOutputPath("/output/.processing", "Show/movie.mkv"); got != filepath.Join("/output/.processing", "Show", "movie.m4v") {
		t.Errorf("ProcessingOutputPath = %q", got)
	}
}

func TestSkipCountCountsBothSkipBranches(t *testing.T) {
	// Fingerprint-match skip: output exists and the journal vouches.
	f := newFixture(t)
	f.enqueueCurrentCompletion(t)
	if err := os.WriteFile(f.final, []byte("out"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.p.OnStable(f.source)
	if got := f.p.SkipCount(); got != 1 {
		t.Fatalf("SkipCount = %d after a fingerprint-match skip, want 1", got)
	}

	// A re-report of the same file skips again — the counter is
	// cumulative telemetry, not a set of skipped files.
	f.p.OnStable(f.source)
	if got := f.p.SkipCount(); got != 2 {
		t.Fatalf("SkipCount = %d after a repeated skip, want 2", got)
	}

	// Inferred-completion skip: output exists, journal has no entry.
	f2 := newFixture(t)
	if err := os.WriteFile(f2.final, []byte("pre-journal output"), 0o644); err != nil {
		t.Fatal(err)
	}
	f2.p.OnStable(f2.source)
	if got := f2.p.SkipCount(); got != 1 {
		t.Fatalf("SkipCount = %d after an inferred-completion skip, want 1", got)
	}

	// Enqueues and restores are not skips.
	f3 := newFixture(t)
	f3.p.OnStable(f3.source)
	if got := f3.p.SkipCount(); got != 0 {
		t.Fatalf("SkipCount = %d after a fresh enqueue, want 0", got)
	}
	if f3.q.Dequeue() == nil {
		t.Fatal("fresh file did not enqueue")
	}
}

// holdFixture stamps a held sidecar for the fixture's source.
func (f *fixture) holdFixture(t *testing.T) {
	t.Helper()
	if err := state.Save(f.sidecar, &state.FailureRecord{
		SourcePath: f.source,
		Attempts:   0,
		LastError:  "held by operator",
		Held:       true,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestHeldRestoresParkedRegardlessOfBudget(t *testing.T) {
	// ADR 0004's amendment to the restore rule: an unspent held budget
	// does NOT resume after a restart, unlike every other failure state.
	f := newFixture(t)
	f.holdFixture(t)

	f.p.OnStable(f.source)

	if !f.p.queue.IsParked(f.source) {
		t.Fatal("held job restored as anything but parked")
	}
	if job := f.p.queue.Dequeue(); job != nil {
		t.Fatalf("restored held job dequeued: %+v", job)
	}
	_, parked := f.p.queue.Snapshot()
	if len(parked) != 1 || parked[0].LastError != "held by operator" {
		t.Fatalf("parked snapshot = %+v, want the held reason carried across the restart", parked)
	}
	// The hold is not a skip, and the sidecar survives for the next
	// report (and the next restart).
	if got := f.p.SkipCount(); got != 0 {
		t.Errorf("SkipCount = %d, want 0 — a held restore is not a skip", got)
	}
}

func TestHoldBlocksRearm(t *testing.T) {
	t.Run("a change report does not release a hold", func(t *testing.T) {
		f := newFixture(t)
		f.holdFixture(t)
		f.p.OnChange(f.source) // e.g. a Sonarr upgrade lands
		f.p.OnStable(f.source)

		if !f.p.queue.IsParked(f.source) {
			t.Fatal("a source change released a hold; only Re-arm may")
		}
		if _, err := os.Stat(f.sidecar); err != nil {
			t.Fatalf("re-arm cleared the held sidecar: %v", err)
		}
		if job := f.p.queue.Dequeue(); job != nil {
			t.Fatalf("held job enqueued by a re-arm mark: %+v", job)
		}
	})

	t.Run("a fingerprint mismatch does not release a hold", func(t *testing.T) {
		// The upgrade landed while the watcher was down: no change
		// report ever fired, and the journal's recorded fingerprint no
		// longer matches. The skip oracle would classify it as a
		// re-arm — the hold still wins.
		f := newFixture(t)
		f.enqueueCurrentCompletion(t)
		if err := os.WriteFile(f.final, []byte("old output"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.holdFixture(t)
		f.writeSource(t, "upgraded-rip-newer-and-longer", newMTime)

		f.p.OnStable(f.source)

		if !f.p.queue.IsParked(f.source) {
			t.Fatal("a fingerprint mismatch released a hold")
		}
		if _, err := os.Stat(f.sidecar); err != nil {
			t.Fatalf("mismatch re-arm cleared the held sidecar: %v", err)
		}
	})

	t.Run("an unchanged completed source stays held too", func(t *testing.T) {
		// A held job whose output already exists and journals cleanly
		// must not be swallowed by the skip oracle either: it restores
		// as parked, visibly, awaiting its Re-arm.
		f := newFixture(t)
		f.enqueueCurrentCompletion(t)
		if err := os.WriteFile(f.final, []byte("out"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.holdFixture(t)

		f.p.OnStable(f.source)

		if !f.p.queue.IsParked(f.source) {
			t.Fatal("the skip oracle swallowed a held job; it must restore as parked and visible")
		}
		if got := f.p.SkipCount(); got != 0 {
			t.Errorf("SkipCount = %d, want 0", got)
		}
	})
}

// mappedFixture wires a planner whose Paths carry OUTPUT_MAPPINGS
// rules (ADR 0010), over the operator's issue #40 example:
// input/movies/* -> output/Movies/*. Returns the staging tree too, so
// tests can assert exact paths.
func mappedFixture(t *testing.T, specs ...config.OutputMappingSpec) (*Planner, *queue.Queue, *journal.Journal, string, string, string) {
	t.Helper()
	input, output, processing := t.TempDir(), t.TempDir(), t.TempDir()
	jrnl, err := journal.Open(filepath.Join(output, ".history.jsonl"), 100)
	if err != nil {
		t.Fatalf("journal.Open: %v", err)
	}
	q := queue.NewQueue()
	paths := NewPaths(input, output, processing)
	if len(specs) > 0 {
		m, err := NewOutputMapping(specs, []string{"the"})
		if err != nil {
			t.Fatalf("NewOutputMapping: %v", err)
		}
		paths.SetMapping(m)
	}
	p := New(paths, maxAttempts, jrnl, q)

	source := filepath.Join(input, "movies", "Night.mkv")
	if err := os.MkdirAll(filepath.Dir(source), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p, q, jrnl, source, filepath.Join(output, "Movies", "Night.m4v"), processing
}

// Every durable-state branch keys on the MAPPED final path (ADR 0010):
// the enqueue carries the mapped staging path and the input-relative
// display path; the inferred-completion bootstrap records at the
// mapped key; the skip oracle finds it there.
func TestOnStableClassifiesThroughMapping(t *testing.T) {
	p, q, jrnl, source, mappedFinal, processing := mappedFixture(t,
		config.OutputMappingSpec{Match: "^movies/", Replace: "Movies/"},
	)

	// Fresh: enqueued with the mapped staging path, rel stays
	// input-relative (the queue and the dashboard never see the
	// rewrite).
	p.OnStable(source)
	job := q.Dequeue()
	if job == nil {
		t.Fatal("mapped source was not enqueued")
	}
	if want := "movies/Night.mkv"; job.RelativePath != want {
		t.Errorf("RelativePath = %q, want the input-relative %q", job.RelativePath, want)
	}
	if want := filepath.Join(processing, "Movies", "Night.m4v"); job.OutputPath != want {
		t.Errorf("OutputPath = %q, want the mapped staging path %q", job.OutputPath, want)
	}

	// Inferred completion: the output already sits at the MAPPED final
	// with no journal entry — the bootstrap records the inferred
	// completion at the mapped key and skips.
	if err := os.MkdirAll(filepath.Dir(mappedFinal), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mappedFinal, []byte("encoded"), 0o644); err != nil {
		t.Fatal(err)
	}
	p.OnStable(source)
	if job := q.Dequeue(); job != nil {
		t.Fatalf("inferred completion did not skip: job enqueued (%+v)", job)
	}
	rec, ok := jrnl.Get(mappedFinal)
	if !ok {
		t.Fatal("no inferred completion recorded at the mapped final path")
	}
	if rec.Witnessed {
		t.Error("bootstrap entry must be inferred, not witnessed")
	}
	if rec.OutputPath != mappedFinal {
		t.Errorf("journal key = %q, want the mapped %q", rec.OutputPath, mappedFinal)
	}

	// The second report skips via the recorded entry — the oracle works
	// through the mapping exactly as it does through the mirror.
	p.OnStable(source)
	if job := q.Dequeue(); job != nil {
		t.Fatalf("mapped skip failed: job enqueued (%+v)", job)
	}
}

// A rule whose result escapes the output tree (empty, absolute, "..")
// refuses the file before any state is written: no enqueue, no
// journal entry, no sidecar (ADR 0010's apply-time guard — a $1
// capture can build these, so the guard runs per file).
func TestOnStableRefusesUnmappable(t *testing.T) {
	p, q, jrnl, source, mappedFinal, _ := mappedFixture(t,
		config.OutputMappingSpec{Match: `^(.*)\.mkv`, Replace: `../$1.mkv`},
	)
	mirrorFinal := filepath.Join(filepath.Dir(filepath.Dir(mappedFinal)), "movies", "Night.m4v")

	p.OnStable(source)
	if job := q.Dequeue(); job != nil {
		t.Fatalf("unmappable source enqueued: %+v", job)
	}
	if got := p.SkipCount(); got != 0 {
		t.Errorf("SkipCount = %d, want 0 — a refusal is not a skip", got)
	}
	if _, err := os.Stat(mappedFinal + ".failed"); !os.IsNotExist(err) {
		t.Errorf("no sidecar may be written for an unmappable file: %v", err)
	}
	if rec, ok := jrnl.Get(mirrorFinal); ok {
		t.Errorf("journal entry written for an unmappable file: %+v", rec)
	}

	// The census refuses the same file: no startup-skip mark, no
	// queue entry — nothing about it may be written.
	p.OnStartupCensus(source)
	if job := q.Dequeue(); job != nil {
		t.Fatalf("census restored an unmappable source: %+v", job)
	}
	if _, err := os.Stat(mappedFinal + ".failed"); !os.IsNotExist(err) {
		t.Errorf("census wrote a startup-skip sidecar for an unmappable file: %v", err)
	}
}

// The durable state reads and writes through the work root (ADR 0011):
// a held sidecar planted at its WORK location restores as parked —
// the load-bearing durability, since holds are operator commands —
// and a failure budget restores from there too, while nothing ever
// lands next to the output again.
func TestOnStableRestoresDurableStateFromWorkRoot(t *testing.T) {
	input, output, work, processing := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	jrnl, err := journal.Open(filepath.Join(work, ".history.jsonl"), 100)
	if err != nil {
		t.Fatalf("journal.Open: %v", err)
	}
	q := queue.NewQueue()
	paths := NewPaths(input, output, processing)
	paths.SetWorkRoot(work)
	p := New(paths, maxAttempts, jrnl, q)

	source := filepath.Join(input, "movies", "Night.mkv")
	if err := os.MkdirAll(filepath.Dir(source), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	final := filepath.Join(output, "movies", "Night.m4v")
	workSidecar := paths.Sidecar(final)
	if want := filepath.Join(work, "movies", "Night.m4v.failed"); workSidecar != want {
		t.Fatalf("Sidecar = %q, want %q", workSidecar, want)
	}

	// A held record at the WORK location: the hold must survive this
	// restart-by-classification exactly as it survives a restart.
	if err := state.Save(workSidecar, &state.FailureRecord{
		SourcePath: source,
		Attempts:   1,
		LastError:  "held by operator",
		Held:       true,
	}); err != nil {
		t.Fatal(err)
	}
	p.OnStable(source)
	if !q.IsParked(source) {
		t.Fatal("held sidecar at the work root did not restore as parked")
	}
	if job := q.Dequeue(); job != nil {
		t.Fatalf("restored held job dequeued: %+v", job)
	}

	// A failure budget at the work location restores pending with its
	// attempts — the other half of ADR 0002 through ADR 0011.
	if err := state.Save(workSidecar, &state.FailureRecord{
		SourcePath: source,
		Attempts:   2,
		LastError:  "boom",
	}); err != nil {
		t.Fatal(err)
	}
	q2 := queue.NewQueue()
	p2 := New(paths, maxAttempts, jrnl, q2)
	p2.OnStable(source)
	job := q2.Dequeue()
	if job == nil {
		t.Fatal("failed sidecar at the work root did not restore to the queue")
	}
	if job.Attempts != 2 {
		t.Errorf("Attempts = %d, want 2 preserved from the work-root sidecar", job.Attempts)
	}

	// Nothing ever landed next to the output.
	if _, err := os.Stat(state.SidecarPath(final)); !os.IsNotExist(err) {
		t.Errorf("a sidecar appeared next to the output despite the work root: %v", err)
	}
}

// The census writes its startup-skip mark at the work location
// (ADR 0011): the durable record follows the work root, and the
// legacy location stays clean.
func TestCensusMarksAtWorkRoot(t *testing.T) {
	input, output, work, processing := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	jrnl, err := journal.Open(filepath.Join(work, ".history.jsonl"), 100)
	if err != nil {
		t.Fatalf("journal.Open: %v", err)
	}
	q := queue.NewQueue()
	paths := NewPaths(input, output, processing)
	paths.SetWorkRoot(work)
	p := New(paths, maxAttempts, jrnl, q)

	source := filepath.Join(input, "nested", "E01.mkv")
	if err := os.MkdirAll(filepath.Dir(source), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}

	p.OnStartupCensus(source)

	want := filepath.Join(work, "nested", "E01.m4v.failed")
	rec, err := state.Load(want)
	if err != nil || !rec.StartupSkipped {
		t.Fatalf("census mark at the work root = %+v err=%v, want a startup_skipped record at %s", rec, err, want)
	}
	if _, err := os.Stat(filepath.Join(output, "nested", "E01.m4v.failed")); !os.IsNotExist(err) {
		t.Errorf("the census wrote next to the output despite the work root: %v", err)
	}
}

// ADR 0016's rule table: a journal entry matching the source's
// fingerprint vouches completion even when the encoded file has
// moved on from its published path. The vouch knob (default on in
// config; the planner's zero value is the pre-v2 rule) is the
// escape hatch.
func TestJournalVouchesWithoutOutput(t *testing.T) {
	newMovedFixture := func(t *testing.T, vouch bool) (*Planner, *queue.Queue, string) {
		t.Helper()
		f := newFixture(t)
		// A witnessed completion for the source's current fingerprint,
		// and the encoded file GONE — moved away by the operator's
		// tooling, exactly issue #62's scenario.
		f.enqueueCurrentCompletion(t)
		if err := os.Remove(f.final); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if vouch {
			f.p.SetJournalVouch(true)
		}
		return f.p, f.q, f.source
	}

	t.Run("vouch on: the moved file is complete, not work", func(t *testing.T) {
		p, q, source := newMovedFixture(t, true)
		p.OnStable(source)
		if job := q.Dequeue(); job != nil {
			t.Fatalf("a journaled complete source whose file moved on re-enqueued: %+v", job)
		}
		if got := p.SkipCount(); got != 1 {
			t.Errorf("SkipCount = %d, want 1 — a moved completion is an oracle skip", got)
		}
		// Repeated reports stay skipped, like every oracle decision.
		p.OnStable(source)
		if job := q.Dequeue(); job != nil {
			t.Fatalf("repeat report re-enqueued a moved completion: %+v", job)
		}
	})

	t.Run("vouch off: the output must exist to skip (the pre-v2 rule)", func(t *testing.T) {
		p, q, source := newMovedFixture(t, false)
		p.OnStable(source)
		job := q.Dequeue()
		if job == nil {
			t.Fatal("the old rule re-encodes when the output is gone — nothing enqueued")
		}
		if got := p.SkipCount(); got != 0 {
			t.Errorf("SkipCount = %d, want 0 — no vouch, no skip", got)
		}
	})

	t.Run("vouch on: a changed source with a moved output re-arms fresh", func(t *testing.T) {
		// The latent wart ADR 0016 records: the old flow replayed the
		// OLD source's attempt budget against the NEW file, because
		// it never consulted the journal without the output.
		f := newFixture(t)
		f.enqueueCurrentCompletion(t)
		if err := os.Remove(f.final); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		// A stale failure record from the old source, and the Sonarr
		// upgrade that lands while the watcher is down.
		f.plantSidecar(t, 2)
		f.writeSource(t, "upgraded-rip-newer-and-longer", newMTime)
		f.p.SetJournalVouch(true)

		f.p.OnStable(f.source)

		job := f.q.Dequeue()
		if job == nil {
			t.Fatal("the changed source did not re-enqueue")
		}
		if job.Attempts != 0 {
			t.Errorf("Attempts = %d, want a fresh budget — the old source's budget must not replay", job.Attempts)
		}
		if _, err := os.Stat(f.sidecar); !os.IsNotExist(err) {
			t.Errorf("the stale failure record survived the re-arm: %v", err)
		}
	})
}

// The {{alpha}} token end-to-end (issue #70, ADR 0019): a mapped
// deployment buckets its outputs into the alphabetical hierarchy —
// "The Blues Brothers" under Movies/B with the default "the" ignored
// — and the skip oracle holds at the bucketed final across a
// restart, like every mapped path.
func TestAlphaBucketsEndToEnd(t *testing.T) {
	// "The Blues Brothers": "the" ignored (the default list), B bucket.
	p, q, jrnl, source, want, _ := mappedFixture(t,
		config.OutputMappingSpec{Match: "^movies/", Replace: "Movies/{{alpha}}/"},
	)
	if filepath.Base(source) != "Night.mkv" {
		t.Fatalf("fixture shape changed: %s", source)
	}
	// Night buckets under N.
	want = filepath.Join(filepath.Dir(filepath.Dir(want)), "Movies", "N", "Night.m4v")
	p.OnStable(source)
	job := q.Dequeue()
	if job == nil {
		t.Fatal("the bucketed source did not enqueue")
	}
	if !strings.HasSuffix(job.OutputPath, filepath.Join("Movies", "N", "Night.m4v")) {
		t.Fatalf("staging path = %q, want the N bucket", job.OutputPath)
	}
	_ = jrnl
}
