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

// The census (ADR 0009) marks only what would have started work at
// startup; everything durable defers to the normal flow. Each case
// below pins one classification branch.
func TestCensusMarksFreshFile(t *testing.T) {
	f := newFixture(t)

	f.p.OnStartupCensus(f.source)

	rec, err := state.Load(f.sidecar)
	if err != nil || !rec.StartupSkipped {
		t.Fatalf("sidecar after census = %+v err=%v, want a startup-skipped record", rec, err)
	}
	_, parked := f.q.Snapshot()
	if len(parked) != 1 || !parked[0].StartupSkip {
		t.Fatalf("queue after census = %+v, want one startup-skipped entry", parked)
	}
	if got := f.p.SkipCount(); got != 0 {
		t.Errorf("census marking moved the oracle's skip counter to %d — the census must never touch it", got)
	}
}

func TestCensusDefersToDurableState(t *testing.T) {
	t.Run("held sidecar", func(t *testing.T) {
		f := newFixture(t)
		state.Save(f.sidecar, &state.FailureRecord{SourcePath: f.source, Held: true})

		f.p.OnStartupCensus(f.source)

		rec, err := state.Load(f.sidecar)
		if err != nil || rec.StartupSkipped {
			t.Fatalf("census overwrote a hold: %+v err=%v", rec, err)
		}
		// The normal flow it deferred to restores the hold.
		f.p.OnStable(f.source)
		if !f.q.IsParked(f.source) {
			t.Error("deferred held file was not restored held by the normal flow")
		}
	})

	t.Run("unspent failure sidecar re-queues", func(t *testing.T) {
		f := newFixture(t)
		state.Save(f.sidecar, &state.FailureRecord{SourcePath: f.source, Attempts: 1, LastError: "boom"})

		f.p.OnStartupCensus(f.source)
		f.p.OnStable(f.source)

		if job := f.q.Dequeue(); job == nil {
			t.Error("an unspent failure budget must re-queue at the census startup, exactly as the operator specified")
		}
	})

	t.Run("journaled completion", func(t *testing.T) {
		f := newFixture(t)
		writeOutput := func() {
			if err := os.MkdirAll(filepath.Dir(f.final), 0o775); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.final, []byte("encoded"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		writeOutput()
		info, err := os.Stat(f.source)
		if err != nil {
			t.Fatal(err)
		}
		f.jrnl.Append(journal.Record{
			SourcePath: f.source, OutputPath: f.final,
			SourceSize: info.Size(), SourceModTime: info.ModTime(), Witnessed: true,
		})

		f.p.OnStartupCensus(f.source)
		f.p.OnStable(f.source)

		if rec, err := state.Load(f.sidecar); err == nil && rec.StartupSkipped {
			t.Fatal("census marked a journaled completion — it must defer to the oracle's own skip")
		}
		if got := f.p.SkipCount(); got != 1 {
			t.Errorf("skip counter = %d, want the oracle's single skip (counted once)", got)
		}
	})

	t.Run("inferred completion candidate", func(t *testing.T) {
		f := newFixture(t)
		if err := os.MkdirAll(filepath.Dir(f.final), 0o775); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f.final, []byte("encoded"), 0o644); err != nil {
			t.Fatal(err)
		}

		f.p.OnStartupCensus(f.source)
		f.p.OnStable(f.source)

		if rec, err := state.Load(f.sidecar); err == nil && rec.StartupSkipped {
			t.Fatal("census marked an inferred-completion candidate — that branch records its own durable skip")
		}
		if _, ok := f.jrnl.Get(f.final); !ok {
			t.Error("the deferred candidate never gained its inferred-completion journal entry")
		}
	})
}

// A journaled output whose source changed *before* the census is work
// the census exists to suppress: it is marked, and the planner's
// restore order must keep the startup-skip branch above the journal
// mismatch, or every rediscovery would re-arm the file into encoding.
func TestCensusMarksChangedBeforeStartup(t *testing.T) {
	f := newFixture(t)
	if err := os.MkdirAll(filepath.Dir(f.final), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.final, []byte("encoded"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The journal vouches for a fingerprint the source no longer has.
	f.jrnl.Append(journal.Record{
		SourcePath: f.source, OutputPath: f.final,
		SourceSize: 1, SourceModTime: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), Witnessed: true,
	})

	f.p.OnStartupCensus(f.source)
	f.p.OnStable(f.source)

	rec, err := state.Load(f.sidecar)
	if err != nil || !rec.StartupSkipped {
		t.Fatalf("a changed-before-startup file must be marked, got %+v err=%v", rec, err)
	}
	if job := f.q.Dequeue(); job != nil {
		t.Fatalf("the mismatch re-armed the file into work: %+v", job)
	}
	_, parked := f.q.Snapshot()
	if len(parked) != 1 || !parked[0].StartupSkip {
		t.Fatalf("queue = %+v, want one startup-skipped entry, no encode", parked)
	}
}

// A startup-skipped file across a restart: the sidecar restores into
// the blue list and never dequeues; a source change re-arms it by
// itself — the re-arm clears the sidecar and enqueues.
func TestStartupSkipRestoresAndRearmsOnChange(t *testing.T) {
	f := newFixture(t)

	f.p.OnStartupCensus(f.source)
	f.p.OnStable(f.source) // the flush's own report: idempotent

	// A restart's discovery pass.
	f.p.OnStable(f.source)
	_, parked := f.q.Snapshot()
	if len(parked) != 1 || !parked[0].StartupSkip {
		t.Fatalf("restart restore = %+v, want the startup-skipped entry once", parked)
	}

	// The source changes after startup: re-arm.
	f.p.OnChange(f.source)
	f.writeSource(t, "upgraded-content", newMTime)
	f.p.OnStable(f.source)

	if job := f.q.Dequeue(); job == nil {
		t.Fatal("a changed source must re-arm out of the startup skip")
	}
	if _, err := os.Stat(f.sidecar); !os.IsNotExist(err) {
		t.Errorf("the re-arm must clear the startup-skip sidecar: %v", err)
	}
	_, parked = f.q.Snapshot()
	if len(parked) != 0 {
		t.Fatalf("parked after re-arm = %+v, want empty", parked)
	}
}

// The census runs once per option activation: the marker is the
// once-ness (ADR 0009).
func TestStartupCensusMarkerOnceNess(t *testing.T) {
	out := t.TempDir()
	if !StartupCensusDue(out) {
		t.Fatal("census must be due on a fresh output tree")
	}
	if err := MarkStartupCensusDone(out); err != nil {
		t.Fatalf("MarkStartupCensusDone: %v", err)
	}
	if StartupCensusDue(out) {
		t.Error("census is due again after the marker was written")
	}
	if _, err := os.Stat(StartupCensusMarkerPath(out)); err != nil {
		t.Errorf("marker missing at %s: %v", StartupCensusMarkerPath(out), err)
	}
}

// The blind spot that survived every gate until the real soak: a
// nested file's sidecar lives in a mirrored output subdirectory that
// a fresh tree does not have, and nothing but an encode ever created
// those directories. The census must mark nested files — Save owns
// the parent's existence now.
func TestCensusMarksNestedPathsInFreshTree(t *testing.T) {
	input, output, processing := t.TempDir(), t.TempDir(), t.TempDir()
	jrnl, err := journal.Open(filepath.Join(output, ".history.jsonl"), 100)
	if err != nil {
		t.Fatalf("journal.Open: %v", err)
	}
	q := queue.NewQueue()
	p := New(NewPaths(input, output, processing), maxAttempts, jrnl, q)

	source := filepath.Join(input, "The Chosen", "Season 06", "E01.mkv")
	if err := os.MkdirAll(filepath.Dir(source), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}

	p.OnStartupCensus(source)

	sidecar := filepath.Join(output, "The Chosen", "Season 06", "E01.m4v.failed")
	rec, err := state.Load(sidecar)
	if err != nil || !rec.StartupSkipped {
		t.Fatalf("nested census mark = %+v err=%v — the sidecar must land in the mirrored subdirectory", rec, err)
	}
	_, parked := q.Snapshot()
	if len(parked) != 1 || !parked[0].StartupSkip {
		t.Fatalf("queue = %+v, want the nested file parked as startup-skipped", parked)
	}
}
