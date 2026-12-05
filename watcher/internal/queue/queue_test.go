package queue

import "testing"

// jobAt dequeues and returns the current job, failing the test when the
// queue is empty.
func jobAt(t *testing.T, q *Queue) *Job {
	t.Helper()
	job := q.Dequeue()
	if job == nil {
		t.Fatal("Dequeue returned nil, want a ready job")
	}
	return job
}

func TestEnqueueDedupesBySourcePath(t *testing.T) {
	q := NewQueue()
	q.Enqueue("/in/a.mkv", "/out/.processing/a.m4v", "a.mkv", false)
	q.Enqueue("/in/a.mkv", "/out/.processing/a2.m4v", "a.mkv", false)

	if q.Length() != 1 {
		t.Fatalf("Length = %d, want dedupe to 1", q.Length())
	}
	job := jobAt(t, q)
	if job.OutputPath != "/out/.processing/a2.m4v" {
		t.Errorf("OutputPath = %q, want refreshed to the latest enqueue", job.OutputPath)
	}
	if job.Status != StatusRunning {
		t.Errorf("Status = %v, want Dequeue to mark the job running", job.Status)
	}
}

func TestEnqueuePreservesAttemptsUnlessReset(t *testing.T) {
	q := NewQueue()
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	q.MarkFailed("/in/a.mkv", "boom", 5)

	// A re-discovery of the same (unchanged) file must not reset the
	// attempt budget.
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	job := jobAt(t, q)
	if job.Attempts != 1 || job.LastError != "boom" {
		t.Errorf("attempts=%d lastError=%q, want preserved (1, boom)", job.Attempts, job.LastError)
	}

	// ...while a source change (re-arm) resets it.
	q.MarkFailed("/in/a.mkv", "boom2", 5)
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", true)
	job = jobAt(t, q)
	if job.Attempts != 0 || job.LastError != "" {
		t.Errorf("attempts=%d lastError=%q, want reset by re-arm enqueue", job.Attempts, job.LastError)
	}
}

func TestMarkFailedParksAtMaxAttempts(t *testing.T) {
	q := NewQueue()
	const max = 3
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)

	for i := 1; i <= max; i++ {
		q.MarkFailed("/in/a.mkv", "err", max)
	}
	if !q.IsParked("/in/a.mkv") {
		t.Fatal("job not parked after reaching the attempt budget")
	}
	if q.Length() != 0 {
		t.Errorf("Length = %d, want parked job out of the ready set", q.Length())
	}

	// A rediscovery of an unchanged source must not revive a parked job.
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	if !q.IsParked("/in/a.mkv") || q.Length() != 0 {
		t.Error("plain enqueue revived a parked job; only re-arm (reset) may")
	}

	// Re-arm moves it back with a fresh budget.
	if !q.Rearm("/in/a.mkv") {
		t.Fatal("Rearm reported no parked job")
	}
	job := jobAt(t, q)
	if job.Attempts != 0 {
		t.Errorf("Attempts = %d after rearm, want 0", job.Attempts)
	}
	if q.Rearm("/in/a.mkv") {
		t.Error("second Rearm should report nothing left to re-arm")
	}
}

func TestRestoreFailedSeedsFromSidecar(t *testing.T) {
	const max = 5

	t.Run("partial budget re-enqueues pending with attempts", func(t *testing.T) {
		q := NewQueue()
		q.RestoreFailed("/in/a.mkv", "/proc/a.m4v", "a.mkv", 2, "boom", max)
		job := jobAt(t, q)
		if job.Attempts != 2 || job.LastError != "boom" {
			t.Errorf("attempts=%d lastError=%q, want the sidecar's (2, boom)", job.Attempts, job.LastError)
		}
		if job.Status != StatusRunning {
			t.Errorf("Status = %v, want a dequeuable pending job", job.Status)
		}
	})

	t.Run("spent budget parks", func(t *testing.T) {
		q := NewQueue()
		q.RestoreFailed("/in/a.mkv", "/proc/a.m4v", "a.mkv", max, "boom", max)
		if !q.IsParked("/in/a.mkv") {
			t.Fatal("restored job not parked at the spent budget")
		}
		if q.Length() != 0 {
			t.Errorf("Length = %d, want parked job out of the ready set", q.Length())
		}
	})

	t.Run("a job the queue already tracks is not clobbered", func(t *testing.T) {
		q := NewQueue()
		q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
		q.MarkFailed("/in/a.mkv", "boom", max) // attempts=1, still ready
		q.RestoreFailed("/in/a.mkv", "/proc/a.m4v", "a.mkv", max, "boom", max)
		job := jobAt(t, q)
		if job.Attempts != 1 {
			t.Errorf("Attempts = %d, want the queue's own tracking (1) to win over the sidecar (%d)", job.Attempts, max)
		}
		if q.IsParked("/in/a.mkv") {
			t.Error("restore demoted a ready job to parked")
		}
	})
}

func TestPauseBlocksDequeueUntilResume(t *testing.T) {
	q := NewQueue()
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	job := jobAt(t, q) // in-flight; Pause must never touch it

	q.Pause()
	if !q.Paused() {
		t.Fatal("Paused = false after Pause")
	}
	q.Enqueue("/in/b.mkv", "/proc/b.m4v", "b.mkv", false)
	if got := q.Dequeue(); got != nil {
		t.Fatalf("Dequeue while paused returned %+v, want nil", got)
	}

	// Workers finish in-flight encodes: the running job stays owned by
	// its worker, and its completion is unaffected by the pause.
	q.Resume()
	if q.Paused() {
		t.Fatal("Paused = true after Resume")
	}
	pending := jobAt(t, q)
	if pending.SourcePath != "/in/b.mkv" {
		t.Fatalf("Dequeue after resume = %q, want the pending job", pending.SourcePath)
	}
	_ = job
}

func TestMarkCancelledParksWithoutSpendingAttempts(t *testing.T) {
	q := NewQueue()
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	q.MarkFailed("/in/a.mkv", "boom", 5) // attempts=1, still ready
	job := jobAt(t, q)

	q.MarkCancelled("/in/a.mkv", "cancelled by operator")

	if !q.IsParked("/in/a.mkv") {
		t.Fatal("job not parked after an operator cancel")
	}
	if q.Length() != 0 {
		t.Errorf("Length = %d, want the cancelled job out of the ready set", q.Length())
	}
	_, parkedJobs := q.Snapshot()
	if len(parkedJobs) != 1 || parkedJobs[0].Attempts != 1 {
		t.Fatalf("parked snapshot = %+v, want attempts preserved at 1", parkedJobs)
	}
	if parkedJobs[0].LastError != "cancelled by operator" {
		t.Errorf("LastError = %q, want the cancel reason", parkedJobs[0].LastError)
	}
	_ = job

	// Re-armable: the parked job comes back with a fresh budget.
	if !q.Rearm("/in/a.mkv") {
		t.Fatal("a cancelled job must remain re-armable")
	}
	rearmed := jobAt(t, q)
	if rearmed.Attempts != 0 {
		t.Errorf("Attempts = %d after re-arm, want a fresh budget", rearmed.Attempts)
	}
}

func TestSourceChangeRearmSurvivesTheCancelTeardown(t *testing.T) {
	// The race the dashboard soak exposed: the poller re-arms a changed
	// file while the old job's cancelled encode is still winding down,
	// and the teardown then removed the fresh cycle from the queue —
	// the file vanished from every surface until some later filesystem
	// event re-marked it.
	q := NewQueue()
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	jobAt(t, q) // running

	// The re-arm enqueue lands first (stability window elapsed before
	// the killed process finished reporting).
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", true)

	// Then the old job's teardown.
	q.MarkDone("/in/a.mkv")

	// The fresh cycle survives the old job's exit: pending, dequeuable,
	// fresh budget.
	ready, _ := q.Snapshot()
	if len(ready) != 1 || ready[0].Status != StatusPending {
		t.Fatalf("ready after the teardown = %+v, want the re-armed job pending", ready)
	}
	if job := q.Dequeue(); job == nil || job.Attempts != 0 {
		t.Fatalf("re-armed job = %+v, want dequeuable with a fresh budget", job)
	}
}

func TestMarkDoneRemovesOnlyTheRunningEntry(t *testing.T) {
	q := NewQueue()
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	q.Enqueue("/in/b.mkv", "/proc/b.m4v", "b.mkv", false)
	jobAt(t, q) // a.mkv running; b.mkv pending

	// A pending entry is not a running job's teardown to remove.
	q.MarkDone("/in/b.mkv")
	if q.Length() != 2 {
		t.Fatalf("Length = %d after MarkDone of a pending job, want 2", q.Length())
	}

	// The running one goes.
	q.MarkDone("/in/a.mkv")
	ready, _ := q.Snapshot()
	if len(ready) != 1 || ready[0].SourcePath != "/in/b.mkv" {
		t.Fatalf("ready = %+v, want only the pending b.mkv", ready)
	}
}

func TestSnapshotReturnsCopiesSplitBySet(t *testing.T) {
	q := NewQueue()
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	q.Enqueue("/in/b.mkv", "/proc/b.m4v", "b.mkv", false)
	jobAt(t, q) // a.mkv running
	q.Enqueue("/in/c.mkv", "/proc/c.m4v", "c.mkv", false)
	q.MarkFailed("/in/c.mkv", "boom", 1) // parks at max=1

	ready, parked := q.Snapshot()
	if len(ready) != 2 || len(parked) != 1 {
		t.Fatalf("snapshot sizes = ready:%d parked:%d, want 2/1", len(ready), len(parked))
	}
	bySource := map[string]Job{}
	for _, job := range ready {
		bySource[job.SourcePath] = job
	}
	if bySource["/in/a.mkv"].Status != StatusRunning {
		t.Errorf("a.mkv status = %v, want running", bySource["/in/a.mkv"].Status)
	}
	if bySource["/in/b.mkv"].Status != StatusPending {
		t.Errorf("b.mkv status = %v, want pending", bySource["/in/b.mkv"].Status)
	}
	if parked[0].SourcePath != "/in/c.mkv" || parked[0].Status != StatusParked {
		t.Errorf("parked[0] = %+v, want c.mkv parked", parked[0])
	}

	// Copies: mutating a snapshot view must not leak into the queue.
	ready[0].Attempts = 99
	ready2, _ := q.Snapshot()
	for _, job := range ready2 {
		if job.Attempts == 99 {
			t.Fatal("snapshot mutation leaked into queue state")
		}
	}
}

func TestDequeueIsFIFOByAge(t *testing.T) {
	q := NewQueue()
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	q.Enqueue("/in/b.mkv", "/proc/b.m4v", "b.mkv", false)
	q.Enqueue("/in/c.mkv", "/proc/c.m4v", "c.mkv", false)

	for i, want := range []string{"/in/a.mkv", "/in/b.mkv", "/in/c.mkv"} {
		job := jobAt(t, q)
		if job.SourcePath != want {
			t.Errorf("Dequeue #%d = %q, want %q — FIFO by age is the contract (ADR 0004)", i, job.SourcePath, want)
		}
	}
	if job := q.Dequeue(); job != nil {
		t.Errorf("Dequeue after drain = %+v, want nil", job)
	}
}

func TestRediscoveryKeepsPositionFreshCyclesAppend(t *testing.T) {
	q := NewQueue()
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	q.Enqueue("/in/b.mkv", "/proc/b.m4v", "b.mkv", false)

	// A plain rediscovery of a pending job is the same cycle: it must
	// not jump the queue (map iteration order is not a contract; the
	// seq is).
	q.Enqueue("/in/a.mkv", "/proc/a2.m4v", "a.mkv", false)
	if job := jobAt(t, q); job.SourcePath != "/in/a.mkv" {
		t.Fatalf("rediscovered job lost its position: %+v", job)
	}

	// A re-armed (reset) job is a fresh cycle: it appends behind
	// everything already queued.
	q.Enqueue("/in/c.mkv", "/proc/c.m4v", "c.mkv", false)
	q.MarkCancelled("/in/c.mkv", "cancelled by operator")
	if !q.Rearm("/in/c.mkv") {
		t.Fatal("Rearm reported no parked job")
	}
	if job := jobAt(t, q); job.SourcePath != "/in/b.mkv" {
		t.Fatalf("after re-arm, Dequeue = %q, want b.mkv first", job.SourcePath)
	}
	if job := jobAt(t, q); job.SourcePath != "/in/c.mkv" {
		t.Fatalf("re-armed job = %q, want it appended behind b.mkv", job.SourcePath)
	}
}

func TestMoveUpAndMoveDown(t *testing.T) {
	q := NewQueue()
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	q.Enqueue("/in/b.mkv", "/proc/b.m4v", "b.mkv", false)
	q.Enqueue("/in/c.mkv", "/proc/c.m4v", "c.mkv", false)

	// Move c up two slots: it goes first; a and b keep their relative
	// order behind it (c a b).
	if !q.MoveUp("/in/c.mkv") {
		t.Fatal("MoveUp(c) reported no move")
	}
	if !q.MoveUp("/in/c.mkv") {
		t.Fatal("second MoveUp(c) reported no move")
	}
	for i, want := range []string{"/in/c.mkv", "/in/a.mkv", "/in/b.mkv"} {
		if job := jobAt(t, q); job.SourcePath != want {
			t.Fatalf("after moves, Dequeue #%d = %q, want %q", i, job.SourcePath, want)
		}
	}

	// Boundaries refuse: already first / already last. The drained jobs
	// must leave the ready set first — MarkDone is the worker's
	// teardown — or the re-enqueue just refreshes running entries.
	for _, src := range []string{"/in/c.mkv", "/in/a.mkv", "/in/b.mkv"} {
		q.MarkDone(src)
	}
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	q.Enqueue("/in/b.mkv", "/proc/b.m4v", "b.mkv", false)
	if q.MoveUp("/in/a.mkv") {
		t.Error("MoveUp on the first job reported a move")
	}
	if q.MoveDown("/in/b.mkv") {
		t.Error("MoveDown on the last job reported a move")
	}

	// Move down through the middle.
	if !q.MoveDown("/in/a.mkv") {
		t.Fatal("MoveDown(a) reported no move")
	}
	if job := jobAt(t, q); job.SourcePath != "/in/b.mkv" {
		t.Fatalf("after MoveDown(a), first out = %q, want b.mkv", job.SourcePath)
	}

	// Only pending jobs move; running and unknown refuse.
	running := jobAt(t, q) // a.mkv running
	if q.MoveUp(running.SourcePath) || q.MoveDown(running.SourcePath) {
		t.Error("a running job moved; moves are for queued jobs")
	}
	if q.MoveUp("/in/nope.mkv") {
		t.Error("MoveUp on an unknown source reported a move")
	}
}

func TestMarkHeldParksPendingOnly(t *testing.T) {
	q := NewQueue()
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	q.Enqueue("/in/b.mkv", "/proc/b.m4v", "b.mkv", false)
	running := jobAt(t, q) // FIFO: a.mkv leaves first and runs; b.mkv pending

	held, ok := q.MarkHeld("/in/b.mkv", "held by operator")
	if !ok {
		t.Fatal("MarkHeld refused a pending job")
	}
	if !q.IsParked("/in/b.mkv") {
		t.Fatal("held job not parked")
	}
	if held.LastError != "held by operator" {
		t.Errorf("held reason = %q, want \"held by operator\"", held.LastError)
	}
	if job := q.Dequeue(); job != nil {
		t.Fatalf("held job dequeued: %+v", job)
	}

	// A running job is Cancel's to stop, never Hold's.
	if _, ok := q.MarkHeld(running.SourcePath, "held by operator"); ok {
		t.Error("MarkHeld accepted a running job")
	}
	if _, ok := q.MarkHeld("/in/nope.mkv", "held by operator"); ok {
		t.Error("MarkHeld accepted an unknown source")
	}
}

func TestRestoreHeldParksRegardlessOfBudget(t *testing.T) {
	// The ADR 0004 exception: an unspent held budget does NOT resume
	// after a restart, unlike RestoreFailed's rule.
	q := NewQueue()
	q.RestoreHeld("/in/a.mkv", "/proc/a.m4v", "a.mkv", 0, "held by operator")
	if !q.IsParked("/in/a.mkv") {
		t.Fatal("held restore re-enqueued an unspent budget")
	}
	_, parked := q.Snapshot()
	if len(parked) != 1 || parked[0].LastError != "held by operator" {
		t.Fatalf("parked snapshot = %+v, want the held reason carried", parked)
	}
	if job := q.Dequeue(); job != nil {
		t.Fatalf("restored held job dequeued: %+v", job)
	}

	// Already-known jobs are never demoted, like every restore.
	q2 := NewQueue()
	q2.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	q2.RestoreHeld("/in/a.mkv", "/proc/a.m4v", "a.mkv", 0, "held by operator")
	if job := q2.Dequeue(); job == nil {
		t.Fatal("held restore demoted a ready job out of the queue")
	}
}

func TestMoveTopAndMoveBottom(t *testing.T) {
	q := NewQueue()
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	q.Enqueue("/in/b.mkv", "/proc/b.m4v", "b.mkv", false)
	q.Enqueue("/in/c.mkv", "/proc/c.m4v", "c.mkv", false)
	q.Enqueue("/in/d.mkv", "/proc/d.m4v", "d.mkv", false)

	// Top: d jumps the whole queue; the rest keep their relative order.
	if !q.MoveTop("/in/d.mkv") {
		t.Fatal("MoveTop(d) reported no move")
	}
	// Bottom: a drops behind everyone.
	if !q.MoveBottom("/in/a.mkv") {
		t.Fatal("MoveBottom(a) reported no move")
	}
	for i, want := range []string{"/in/d.mkv", "/in/b.mkv", "/in/c.mkv", "/in/a.mkv"} {
		job := jobAt(t, q)
		if job.SourcePath != want {
			t.Fatalf("Dequeue #%d = %q, want %q", i, job.SourcePath, want)
		}
		q.MarkDone(job.SourcePath)
	}

	// Boundaries refuse: already first / already last / alone.
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	q.Enqueue("/in/b.mkv", "/proc/b.m4v", "b.mkv", false)
	if q.MoveTop("/in/a.mkv") {
		t.Error("MoveTop on the first job reported a move")
	}
	if q.MoveBottom("/in/b.mkv") {
		t.Error("MoveBottom on the last job reported a move")
	}

	// A job alone in the queue is already first and last — both
	// directions refuse. (Built on a fresh queue: MarkDone does not
	// remove pending entries, by its post-race contract.)
	q2 := NewQueue()
	q2.Enqueue("/in/solo.mkv", "/proc/s.m4v", "solo.mkv", false)
	if q2.MoveTop("/in/solo.mkv") || q2.MoveBottom("/in/solo.mkv") {
		t.Error("a job alone in the queue moved; it is already first and last")
	}
	if q.MoveTop("/in/nope.mkv") {
		t.Error("MoveTop on an unknown source reported a move")
	}
}

func TestRemoveDropsPendingAndParkedRefusesRunning(t *testing.T) {
	q := NewQueue()
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	if !q.Remove("/in/a.mkv") {
		t.Fatal("Remove refused a pending job")
	}
	if q.Length() != 0 {
		t.Errorf("Length = %d after Remove, want 0", q.Length())
	}

	// A held (parked) job is removable too — Forget's whole point.
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	q.MarkHeld("/in/a.mkv", "held by operator")
	if !q.Remove("/in/a.mkv") {
		t.Fatal("Remove refused a parked job")
	}
	if q.IsParked("/in/a.mkv") {
		t.Error("parked job survived Remove")
	}

	// A running job refuses: an in-flight encode is Cancel's to stop.
	q.Enqueue("/in/a.mkv", "/proc/a.m4v", "a.mkv", false)
	q.Enqueue("/in/b.mkv", "/proc/b.m4v", "b.mkv", false)
	jobAt(t, q) // a.mkv leaves first (FIFO) and runs
	if q.Remove("/in/a.mkv") {
		t.Error("Remove accepted a running job")
	}
	if q.Remove("/in/nope.mkv") {
		t.Error("Remove accepted an unknown source")
	}
}

// The startup-skip family (ADR 0009): restore parks with the flag —
// never dequeued — and both release paths (Rearm, and a reset
// Enqueue, which is what a source-change re-arm drives) clear it, so
// a released job can never display as skipped again.
func TestRestoreStartupSkippedParksAndReleases(t *testing.T) {
	q := NewQueue()

	q.RestoreStartupSkipped("/in/a.mkv", "/out/.processing/a.m4v", "a.mkv", "skipped at startup")
	if job := q.Dequeue(); job != nil {
		t.Fatalf("a startup-skipped job was dequeued: %+v", job)
	}
	ready, parked := q.Snapshot()
	if len(ready) != 0 {
		t.Fatalf("startup skip landed in the ready set: %+v", ready)
	}
	if len(parked) != 1 || !parked[0].StartupSkip || parked[0].LastError != "skipped at startup" {
		t.Fatalf("parked = %+v, want one startup-skipped entry", parked)
	}

	if !q.Rearm("/in/a.mkv") {
		t.Fatal("Re-arm must release a startup-skipped job")
	}
	ready, parked = q.Snapshot()
	if len(parked) != 0 {
		t.Fatalf("re-arm left a startup-skipped entry parked: %+v", parked)
	}
	job := q.Dequeue()
	if job == nil {
		t.Fatal("re-arm did not requeue the job")
	}
	if job.StartupSkip {
		t.Error("the startup-skip flag survived Re-arm")
	}

	// The reset-Enqueue path (source change) clears the flag too.
	q2 := NewQueue()
	q2.RestoreStartupSkipped("/in/b.mkv", "/out/.processing/b.m4v", "b.mkv", "skipped at startup")
	q2.Enqueue("/in/b.mkv", "/out/.processing/b.m4v", "b.mkv", true)
	job = q2.Dequeue()
	if job == nil || job.StartupSkip {
		t.Fatalf("reset enqueue did not clear the flag: %+v", job)
	}
}
