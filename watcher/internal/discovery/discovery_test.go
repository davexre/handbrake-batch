package discovery

import (
	"os"
	"path/filepath"
	"testing"
	"time"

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
	p := New(input, output, processing, maxAttempts, jrnl, q)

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

func TestPendingRearmsShowsTheConsoleOnlyPromise(t *testing.T) {
	// A changed source (the mid-encode Sonarr-upgrade case) holds a
	// re-arm mark until its next stable report — the state the
	// dashboard must show between the cancel and the re-enqueue.
	f := newFixture(t)
	f.p.OnChange(f.source)

	got := f.p.PendingRearms()
	if len(got) != 1 || got[0] != f.source {
		t.Fatalf("PendingRearms = %v, want [%s]", got, f.source)
	}

	// The next stable report consumes the mark (fresh-enqueues here,
	// no journal or output yet).
	f.p.OnStable(f.source)
	if got = f.p.PendingRearms(); len(got) != 0 {
		t.Fatalf("PendingRearms after the stable report = %v, want empty", got)
	}

	// A mark whose source vanished is consumed, not listed forever —
	// nothing will ever report it stable again, and a recreated file
	// re-marks itself through the poller's change event.
	f.p.OnChange(f.source)
	if err := os.Remove(f.source); err != nil {
		t.Fatal(err)
	}
	if got = f.p.PendingRearms(); len(got) != 0 {
		t.Fatalf("PendingRearms with a vanished source = %v, want empty", got)
	}
	if got = f.p.PendingRearms(); len(got) != 0 {
		t.Fatalf("vanished mark resurrected on a later read: %v", got)
	}
	if f3 := newFixture(t); len(f3.p.PendingRearms()) != 0 {
		t.Fatalf("a fresh planner lists re-arms: %v", f3.p.PendingRearms())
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
