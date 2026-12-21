package queue

import (

	"handbrake-batch/watcher/internal/selection"
	"sync"
	"time"
)

// JobStatus tracks where a job is in its lifecycle.
type JobStatus int

const (
	StatusPending JobStatus = iota
	StatusRunning
	StatusDone
	StatusParked
)

// Job represents a single input file tracked through the watcher's queue,
// from discovery to encode to publish or park.
type Job struct {
	SourcePath   string
	OutputPath   string
	RelativePath string
	Status       JobStatus
	Attempts     int
	LastError    string
	CreatedAt    int64 // unix nanoseconds
	// StartupSkip marks a job restored from a startup_skipped sidecar
	// (ADR 0009): parked-class — never dequeued, re-armable — but
	// displayed as its own blue list, never mixed into the parked
	// rows. Held rides the parked family the same way.
	StartupSkip bool
	// Override is the job's one-shot encode override (ADR 0018):
	// opaque to the queue — it rides from the re-encode command to
	// the worker untouched.
	Override *selection.Override
	// EnqueueSeq orders the pending jobs (ADR 0004): stamped when a job
	// enters the ready set as a fresh cycle — new, re-armed, restored —
	// and preserved across plain rediscovery, which is the same cycle.
	// Dequeue takes the lowest seq: FIFO by age. Manual moves swap seqs
	// with an adjacent pending job; nothing else reorders.
	EnqueueSeq int64
}

// Queue is a thread-safe set of ready jobs. It dedupes by source path and
// tracks parked jobs separately so they are not dequeued until re-armed.
// Paused is deliberately in-memory only: a fresh Queue (i.e. a restart)
// is never paused (GLOSSARY: Pause is not remembered across restarts).
type Queue struct {
	mu      sync.Mutex
	ready   map[string]*Job // keyed by source path
	parked  map[string]*Job // keyed by source path
	paused  bool
	nextSeq int64
}

func NewQueue() *Queue {
	return &Queue{
		ready:  make(map[string]*Job),
		parked: make(map[string]*Job),
	}
}

// Enqueue adds or updates a job. If the job already exists (by source path),
// its output/relative paths are refreshed. Attempt count is preserved unless
// reset is true (used for re-arm). A reset also claims the entry for a fresh
// cycle: if the entry is mid-encode (the source-change cancel case), it
// flips back to pending immediately — the dying worker's teardown must not
// consume the fresh cycle when it catches up — and every fresh cycle is
// stamped to the back of the queue (ADR 0004: fresh cycles append).
// EnqueueWith is Enqueue carrying a one-shot encode override
// (ADR 0018): the re-encode command's instruction rides the
// freshly enqueued cycle. Best-effort by necessity — a running
// cycle enqueues behind itself (issue #22) and the entry exists;
// if it does not, the override is dropped with the cycle.
func (q *Queue) EnqueueWith(sourcePath, outputPath, relativePath string, reset bool, ov *selection.Override) {
	q.Enqueue(sourcePath, outputPath, relativePath, reset)
	q.mu.Lock()
	defer q.mu.Unlock()
	if j, ok := q.ready[sourcePath]; ok {
		j.Override = ov
	}
}

func (q *Queue) Enqueue(sourcePath, outputPath, relativePath string, reset bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if existing, ok := q.ready[sourcePath]; ok {
		existing.OutputPath = outputPath
		existing.RelativePath = relativePath
		if reset {
			existing.Attempts = 0
			existing.LastError = ""
			existing.StartupSkip = false
			existing.Status = StatusPending
			q.stampLocked(existing) // a fresh cycle appends (ADR 0004)
		}
		return
	}
	if existing, ok := q.parked[sourcePath]; ok {
		existing.OutputPath = outputPath
		existing.RelativePath = relativePath
		if reset {
			existing.Attempts = 0
			existing.LastError = ""
			existing.StartupSkip = false
			existing.Status = StatusPending
			q.ready[sourcePath] = existing
			delete(q.parked, sourcePath)
			q.stampLocked(existing) // a fresh cycle appends (ADR 0004)
		}
		return
	}

	job := &Job{
		SourcePath:   sourcePath,
		OutputPath:   outputPath,
		RelativePath: relativePath,
		Status:       StatusPending,
		Attempts:     0,
		CreatedAt:    nowNano(),
	}
	q.stampLocked(job)
	q.ready[sourcePath] = job
}

// stampLocked assigns the next sequence number. Callers hold q.mu.
func (q *Queue) stampLocked(job *Job) {
	q.nextSeq++
	job.EnqueueSeq = q.nextSeq
}

// Dequeue returns the next pending job — the one with the lowest
// EnqueueSeq: FIFO by age (ADR 0004), the deterministic base order that
// manual reordering edits. Returns nil if none are ready. The job is
// marked as running before being returned. While paused, Dequeue always
// returns nil: workers finish their in-flight encodes, then start nothing
// new until Resume (GLOSSARY: Pause).
func (q *Queue) Dequeue() *Job {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.paused {
		return nil
	}
	var best *Job
	for _, job := range q.ready {
		if job.Status != StatusPending {
			continue
		}
		if best == nil || job.EnqueueSeq < best.EnqueueSeq {
			best = job
		}
	}
	if best == nil {
		return nil
	}
	best.Status = StatusRunning
	return best
}

// MarkDone removes this job — a RUNNING entry — from the ready set
// (successfully encoded, skipped, or cancelled by a source change). A
// pending entry for the same source survives: the source-change cancel
// teardown can complete after the poller has already re-armed the file,
// and the fresh cycle must not be deleted by the old job's exit.
func (q *Queue) MarkDone(sourcePath string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if job, ok := q.ready[sourcePath]; ok && job.Status == StatusRunning {
		delete(q.ready, sourcePath)
	}
}

// MarkFailed increments the attempt count. If attempts >= maxAttempts, the
// job is moved to the parked set. Otherwise it stays in ready for retry.
func (q *Queue) MarkFailed(sourcePath, lastError string, maxAttempts int) {
	q.mu.Lock()
	defer q.mu.Unlock()

	job, ok := q.ready[sourcePath]
	if !ok {
		return
	}
	job.Attempts++
	job.LastError = lastError

	if job.Attempts >= maxAttempts {
		job.Status = StatusParked
		q.parked[sourcePath] = job
		delete(q.ready, sourcePath)
	} else {
		job.Status = StatusPending
	}
}

// RestoreFailed seeds a job with its durable failure state at discovery
// time: the attempt count and last error come from its .failed sidecar
// (docs/adr/0002). A spent budget (attempts >= maxAttempts) parks the
// job; a partial budget re-enqueues it as pending with attempts preserved
// — backoff timers start fresh after a restart by design. Jobs already
// known to the queue are left untouched (a running job must not be
// demoted by a rediscovery).
func (q *Queue) RestoreFailed(sourcePath, outputPath, relativePath string, attempts int, lastError string, maxAttempts int) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if _, ok := q.ready[sourcePath]; ok {
		return
	}
	if _, ok := q.parked[sourcePath]; ok {
		return
	}

	job := &Job{
		SourcePath:   sourcePath,
		OutputPath:   outputPath,
		RelativePath: relativePath,
		Attempts:     attempts,
		LastError:    lastError,
		CreatedAt:    nowNano(),
	}
	if attempts >= maxAttempts {
		job.Status = StatusParked
		q.parked[sourcePath] = job
		return
	}
	job.Status = StatusPending
	q.stampLocked(job)
	q.ready[sourcePath] = job
}

// RestoreHeld seeds a held job at discovery time (ADR 0004): parked
// regardless of its attempt budget — the stated exception to
// RestoreFailed's unspent-budget rule, because a hold is deliberate
// exclusion, not a failure budget. Jobs already known to the queue are
// left untouched, like every restore.
func (q *Queue) RestoreHeld(sourcePath, outputPath, relativePath string, attempts int, lastError string) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if _, ok := q.ready[sourcePath]; ok {
		return
	}
	if _, ok := q.parked[sourcePath]; ok {
		return
	}
	job := &Job{
		SourcePath:   sourcePath,
		OutputPath:   outputPath,
		RelativePath: relativePath,
		Attempts:     attempts,
		LastError:    lastError,
		Status:       StatusParked,
		CreatedAt:    nowNano(),
	}
	q.parked[sourcePath] = job
}

// RestoreStartupSkipped seeds a startup-skipped job at census or
// discovery time (ADR 0009): parked-class — never dequeued, never
// retried, released by Rearm or a source change. Jobs already known
// to the queue are left untouched, like every restore.
func (q *Queue) RestoreStartupSkipped(sourcePath, outputPath, relativePath, note string) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if _, ok := q.ready[sourcePath]; ok {
		return
	}
	if _, ok := q.parked[sourcePath]; ok {
		return
	}
	q.parked[sourcePath] = &Job{
		SourcePath:   sourcePath,
		OutputPath:   outputPath,
		RelativePath: relativePath,
		Status:       StatusParked,
		LastError:    note,
		StartupSkip:  true,
		CreatedAt:    nowNano(),
	}
}

// Rearm moves a parked job back to the ready set with a fresh attempt count.
func (q *Queue) Rearm(sourcePath string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	job, ok := q.parked[sourcePath]
	if !ok {
		return false
	}
	job.Attempts = 0
	job.LastError = ""
	job.StartupSkip = false
	job.Status = StatusPending
	q.stampLocked(job) // a fresh cycle appends (ADR 0004)
	q.ready[sourcePath] = job
	delete(q.parked, sourcePath)
	return true
}

// MoveUp swaps a pending job with the queued job before it (ADR 0004:
// manual ordering over the FIFO base). Reports false when the source is
// not a pending job or already encodes first.
func (q *Queue) MoveUp(sourcePath string) bool {
	return q.moveLocked(sourcePath, true)
}

// MoveDown swaps a pending job with the queued job after it. Reports
// false when the source is not a pending job or already encodes last.
func (q *Queue) MoveDown(sourcePath string) bool {
	return q.moveLocked(sourcePath, false)
}

// moveLocked implements MoveUp/MoveDown by swapping EnqueueSeq values
// with the adjacent pending job. Swapping keeps sequences distinct, so
// FIFO order stays total. Callers want q.mu held for the whole find-and-
// swap, or a worker could dequeue mid-move.
func (q *Queue) moveLocked(sourcePath string, up bool) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	job, ok := q.ready[sourcePath]
	if !ok || job.Status != StatusPending {
		return false
	}
	var other *Job
	for _, cand := range q.ready {
		if cand.Status != StatusPending || cand == job {
			continue
		}
		if up && cand.EnqueueSeq < job.EnqueueSeq &&
			(other == nil || cand.EnqueueSeq > other.EnqueueSeq) {
			other = cand
		}
		if !up && cand.EnqueueSeq > job.EnqueueSeq &&
			(other == nil || cand.EnqueueSeq < other.EnqueueSeq) {
			other = cand
		}
	}
	if other == nil {
		return false
	}
	job.EnqueueSeq, other.EnqueueSeq = other.EnqueueSeq, job.EnqueueSeq
	return true
}

// MoveTop sends a pending job to the front of the queue (issue #24):
// its sequence drops below every other pending job's. Reports false
// when the source is not pending or already encodes first.
func (q *Queue) MoveTop(sourcePath string) bool {
	return q.moveToEnd(sourcePath, true)
}

// MoveBottom sends a pending job to the back of the queue. Reports
// false when the source is not pending or already encodes last.
func (q *Queue) MoveBottom(sourcePath string) bool {
	return q.moveToEnd(sourcePath, false)
}

// moveToEnd assigns a sequence strictly below the current minimum
// (top) or above the current maximum (bottom) pending sequence. A job
// that is already at the requested end refuses, matching MoveUp's and
// MoveDown's boundary contract; a job alone in the queue is already
// first and last, so both directions refuse.
func (q *Queue) moveToEnd(sourcePath string, top bool) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	job, ok := q.ready[sourcePath]
	if !ok || job.Status != StatusPending {
		return false
	}
	var bound int64
	found := false
	for _, cand := range q.ready {
		if cand.Status != StatusPending || cand == job {
			continue
		}
		if !found {
			bound = cand.EnqueueSeq
			found = true
		} else if top && cand.EnqueueSeq < bound {
			bound = cand.EnqueueSeq
		} else if !top && cand.EnqueueSeq > bound {
			bound = cand.EnqueueSeq
		}
	}
	if !found {
		return false
	}
	if top && job.EnqueueSeq < bound {
		return false // already first
	}
	if !top && job.EnqueueSeq > bound {
		return false // already last
	}
	if top {
		job.EnqueueSeq = bound - 1
	} else {
		job.EnqueueSeq = bound + 1
	}
	return true
}

// Remove deletes a pending or parked job outright (issue #28: the
// Forget command — the existing output stands, so this cycle is dead).
// Running entries refuse: an in-flight encode is Cancel's to stop.
// Reports whether a job was actually removed.
func (q *Queue) Remove(sourcePath string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	if job, ok := q.ready[sourcePath]; ok && job.Status == StatusPending {
		delete(q.ready, sourcePath)
		return true
	}
	if _, ok := q.parked[sourcePath]; ok {
		delete(q.parked, sourcePath)
		return true
	}
	return false
}

// MarkHeld parks a PENDING job without spending an attempt — the
// operator Hold of ADR 0004: "do not encode this until I say." Unlike
// MarkCancelled it refuses a running job (an in-flight encode is
// Cancel's to stop) so a hold can never race a worker that already owns
// the job. Returns the parked copy, or ok=false when the source was not
// pending.
func (q *Queue) MarkHeld(sourcePath, reason string) (Job, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	job, ok := q.ready[sourcePath]
	if !ok || job.Status != StatusPending {
		return Job{}, false
	}
	job.LastError = reason
	job.Status = StatusParked
	q.parked[sourcePath] = job
	delete(q.ready, sourcePath)
	return *job, true
}

// IsParked returns true if a job is parked (no more retries until re-armed).
func (q *Queue) IsParked(sourcePath string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.parked[sourcePath]
	return ok
}

// Pause stops the queue from handing out new jobs; in-flight encodes run
// to completion. Not persisted: a restart resumes (GLOSSARY: Pause).
func (q *Queue) Pause() {
	q.mu.Lock()
	q.paused = true
	q.mu.Unlock()
}

// Resume lifts a Pause; pending jobs become dequeuable again.
func (q *Queue) Resume() {
	q.mu.Lock()
	q.paused = false
	q.mu.Unlock()
}

// Paused reports whether the queue is paused.
func (q *Queue) Paused() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.paused
}

// MarkCancelled parks a job immediately without spending an attempt —
// the operator Cancel of GLOSSARY: the attempt budget is preserved
// (unlike a failure, which increments, and a source-change cancel,
// which resets), and the job stays parked until re-armed by command or
// source change.
func (q *Queue) MarkCancelled(sourcePath, lastError string) {
	q.mu.Lock()
	defer q.mu.Unlock()

	job, ok := q.ready[sourcePath]
	if !ok {
		return
	}
	job.LastError = lastError
	job.Status = StatusParked
	q.parked[sourcePath] = job
	delete(q.ready, sourcePath)
}

// Snapshot returns copies of the ready (pending + running) and parked
// jobs — the dashboard read surface of ADR 0003. Copies, so readers
// can never mutate queue state by looking at it.
func (q *Queue) Snapshot() (ready, parked []Job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, job := range q.ready {
		ready = append(ready, *job)
	}
	for _, job := range q.parked {
		parked = append(parked, *job)
	}
	return ready, parked
}

// Length returns the number of pending + running jobs in the ready set.
func (q *Queue) Length() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.ready)
}

// nowNano returns the current time as unix nanoseconds.
var nowNano = func() int64 { return time.Now().UnixNano() }
