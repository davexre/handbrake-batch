package queue

import (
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
}

// Queue is a thread-safe set of ready jobs. It dedupes by source path and
// tracks parked jobs separately so they are not dequeued until re-armed.
type Queue struct {
	mu     sync.Mutex
	ready  map[string]*Job // keyed by source path
	parked map[string]*Job // keyed by source path
	nextID int64
}

func NewQueue() *Queue {
	return &Queue{
		ready:  make(map[string]*Job),
		parked: make(map[string]*Job),
	}
}

// Enqueue adds or updates a job. If the job already exists (by source path),
// its output/relative paths are refreshed. Attempt count is preserved unless
// reset is true (used for re-arm).
func (q *Queue) Enqueue(sourcePath, outputPath, relativePath string, reset bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if existing, ok := q.ready[sourcePath]; ok {
		existing.OutputPath = outputPath
		existing.RelativePath = relativePath
		if reset {
			existing.Attempts = 0
			existing.LastError = ""
		}
		return
	}
	if existing, ok := q.parked[sourcePath]; ok {
		existing.OutputPath = outputPath
		existing.RelativePath = relativePath
		if reset {
			existing.Attempts = 0
			existing.LastError = ""
			existing.Status = StatusPending
			q.ready[sourcePath] = existing
			delete(q.parked, sourcePath)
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
	q.ready[sourcePath] = job
}

// Dequeue returns the next pending job, or nil if none are ready. The job is
// marked as running before being returned.
func (q *Queue) Dequeue() *Job {
	q.mu.Lock()
	defer q.mu.Unlock()

	for _, job := range q.ready {
		if job.Status == StatusPending {
			job.Status = StatusRunning
			return job
		}
	}
	return nil
}

// MarkDone removes a job from the ready set (successfully encoded).
func (q *Queue) MarkDone(sourcePath string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.ready, sourcePath)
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
	q.ready[sourcePath] = job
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
	job.Status = StatusPending
	q.ready[sourcePath] = job
	delete(q.parked, sourcePath)
	return true
}

// IsParked returns true if a job is parked (no more retries until re-armed).
func (q *Queue) IsParked(sourcePath string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.parked[sourcePath]
	return ok
}

// Length returns the number of pending + running jobs in the ready set.
func (q *Queue) Length() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.ready)
}

// nowNano returns the current time as unix nanoseconds.
var nowNano = func() int64 { return time.Now().UnixNano() }
