package inflight

import (
	"sync"
	"sync/atomic"
	"testing"
)

// recordedCancel stands in for a context.CancelFunc that counts calls.
func recordedCancel() (cancel func(), fired *atomic.Int64) {
	var n atomic.Int64
	return func() { n.Add(1) }, &n
}

func entryFor(source string) Entry {
	return Entry{SourcePath: source, OutputPath: "/out/.processing/x.m4v", FinalOutputPath: "/out/x.m4v"}
}

func TestStartGetFinishLifecycle(t *testing.T) {
	tr := New()
	cancel, fired := recordedCancel()
	tr.Start(entryFor("/in/a.mkv"), cancel)

	got, ok := tr.Get("/in/a.mkv")
	if !ok {
		t.Fatal("Get after Start reported no entry")
	}
	if got.FinalOutputPath != "/out/x.m4v" {
		t.Errorf("FinalOutputPath = %q, want the registered path", got.FinalOutputPath)
	}

	// Copies: mutating a read-side view must not leak into the tracker.
	got.Progress = 99
	again, _ := tr.Get("/in/a.mkv")
	if again.Progress == 99 {
		t.Error("Get leaked a reference instead of a copy")
	}

	// Finish is the worker's exit; it does not fire the cancel hook.
	tr.Finish("/in/a.mkv")
	if _, ok := tr.Get("/in/a.mkv"); ok {
		t.Error("entry survived Finish")
	}
	if fired.Load() != 0 {
		t.Errorf("cancel fired %d times on Finish, want 0", fired.Load())
	}
}

func TestSetProgressUpdatesRegisteredOnly(t *testing.T) {
	tr := New()
	cancel, _ := recordedCancel()
	tr.Start(entryFor("/in/a.mkv"), cancel)

	// Late progress for an unregistered source must be a no-op, not a
	// resurrection.
	tr.SetProgress("/in/gone.mkv", 50)
	if got := tr.Snapshot(); len(got) != 1 {
		t.Fatalf("Snapshot len = %d, want 1 (no resurrection)", len(got))
	}

	tr.SetProgress("/in/a.mkv", 42.5)
	got, _ := tr.Get("/in/a.mkv")
	if got.Progress != 42.5 {
		t.Errorf("Progress = %v, want 42.5", got.Progress)
	}
}

func TestSnapshotIsSortedBySourcePath(t *testing.T) {
	tr := New()
	for _, src := range []string{"/in/c.mkv", "/in/a.mkv", "/in/b.mkv"} {
		cancel, _ := recordedCancel()
		tr.Start(entryFor(src), cancel)
	}
	got := tr.Snapshot()
	if len(got) != 3 {
		t.Fatalf("Snapshot len = %d, want 3", len(got))
	}
	want := []string{"/in/a.mkv", "/in/b.mkv", "/in/c.mkv"}
	for i, src := range want {
		if got[i].SourcePath != src {
			t.Errorf("Snapshot[%d] = %q, want %q", i, got[i].SourcePath, src)
		}
	}
}

func TestStopRemovesEntryAndSignalsOnce(t *testing.T) {
	tr := New()
	cancel, fired := recordedCancel()
	tr.Start(entryFor("/in/a.mkv"), cancel)

	if !tr.Stop("/in/a.mkv") {
		t.Fatal("Stop reported no running encode")
	}
	if _, ok := tr.Get("/in/a.mkv"); ok {
		t.Error("entry survived Stop")
	}
	if fired.Load() != 1 {
		t.Errorf("cancel fired %d times, want exactly 1", fired.Load())
	}

	// A second Stop (e.g. a second change event) is a no-op.
	if tr.Stop("/in/a.mkv") {
		t.Error("second Stop reported a running encode")
	}
	if fired.Load() != 1 {
		t.Errorf("cancel fired %d times after second Stop, want 1", fired.Load())
	}
}

func TestCancelKeepsEntryMarkedAsOperatorStop(t *testing.T) {
	tr := New()
	cancel, fired := recordedCancel()
	tr.Start(entryFor("/in/a.mkv"), cancel)

	if !tr.Cancel("/in/a.mkv") {
		t.Fatal("Cancel reported no running encode")
	}
	if fired.Load() != 1 {
		t.Errorf("cancel fired %d times, want 1", fired.Load())
	}

	// The entry stays so the worker can distinguish the stop reason.
	if _, ok := tr.Get("/in/a.mkv"); !ok {
		t.Fatal("Cancel removed the entry; the worker cannot read the reason")
	}
	if !tr.OperatorCancelled("/in/a.mkv") {
		t.Error("OperatorCancelled = false after Cancel")
	}

	// The worker's Finish clears it, as it would after any outcome.
	tr.Finish("/in/a.mkv")
	if tr.OperatorCancelled("/in/a.mkv") {
		t.Error("OperatorCancelled = true after Finish")
	}
}

func TestOperatorCancelledDistinguishesSourceChangeStop(t *testing.T) {
	tr := New()
	cancel, _ := recordedCancel()
	tr.Start(entryFor("/in/a.mkv"), cancel)

	// The source-change path (Stop) must not read back as an operator
	// cancel — the two outcomes differ by contract.
	if !tr.Stop("/in/a.mkv") {
		t.Fatal("Stop reported no running encode")
	}
	if tr.OperatorCancelled("/in/a.mkv") {
		t.Error("source-change stop read back as an operator cancel")
	}
}

func TestCancelOnAbsentSourceReportsFalse(t *testing.T) {
	tr := New()
	if tr.Cancel("/in/never.mkv") {
		t.Error("Cancel on an unregistered source reported success")
	}
	if tr.Stop("/in/never.mkv") {
		t.Error("Stop on an unregistered source reported success")
	}
}

func TestConcurrentAccessSerializes(t *testing.T) {
	tr := New()
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			src := "/in/a" + string(rune('a'+w)) + ".mkv"
			cancel, fired := recordedCancel()
			tr.Start(entryFor(src), cancel)
			for p := 0; p < 50; p++ {
				tr.SetProgress(src, float64(p))
				tr.Snapshot()
				tr.Get(src)
				tr.OperatorCancelled(src)
			}
			if w%2 == 0 {
				tr.Stop(src)
			} else {
				tr.Cancel(src)
			}
			if fired.Load() == 0 && w%2 == 0 {
				t.Errorf("worker %d: Stop never fired the cancel hook", w)
			}
			tr.Finish(src)
		}(w)
	}
	wg.Wait()
	if got := tr.Snapshot(); len(got) != 0 {
		t.Errorf("entries survived concurrent finish: %v", got)
	}
}
