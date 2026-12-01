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
