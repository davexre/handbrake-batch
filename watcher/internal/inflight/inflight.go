// Package inflight tracks the encodes currently running in the worker
// pool: live progress from the encode stream, the output paths, and the
// stop hook for cancellations. It was a private map in cmd/watcher
// until ADR 0003 promoted it to a shared type — the worker writes it,
// the HTTP API reads it, and this package is the one home for both.
//
// Two stop paths share the cancel hook but stay distinguishable,
// because their queue outcomes differ (GLOSSARY): a source-file change
// (e.g. a Sonarr quality upgrade) resets the job for a fresh encode
// once it re-stabilizes, while an operator Cancel parks the job with
// its attempt budget preserved.
package inflight

import (
	"context"
	"sort"
	"sync"
)

// Entry is one running encode as readers outside the worker see it.
// Get and Snapshot hand out copies; the cancel hook never leaves this
// package.
type Entry struct {
	SourcePath      string
	OutputPath      string  // staging path under <output>/.processing/ that HandBrakeCLI writes
	FinalOutputPath string  // destination after the atomic move on success
	Progress        float64 // last percentage reported by the encode stream, 0..100
}

// Tracker is a thread-safe set of running encodes keyed by source path.
// The zero value is not usable; call New.
type Tracker struct {
	mu      sync.Mutex
	entries map[string]*tracked
}

// tracked is the worker-side record: the read-side Entry plus the stop
// hook and the operator-stop mark.
type tracked struct {
	entry       Entry
	cancel      context.CancelFunc
	opCancelled bool
}

// New creates an empty Tracker.
func New() *Tracker {
	return &Tracker{entries: make(map[string]*tracked)}
}

// Start registers a running encode and its stop hook, keyed by source
// path.
func (t *Tracker) Start(e Entry, cancel context.CancelFunc) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.entries[e.SourcePath] = &tracked{entry: e, cancel: cancel}
}

// Finish removes the entry when the worker is done with the job,
// whatever the outcome.
func (t *Tracker) Finish(sourcePath string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.entries, sourcePath)
}

// SetProgress records the latest percentage from the encode stream.
// Unregistered sources are ignored — progress arriving after a stop or
// finish must not resurrect an entry.
func (t *Tracker) SetProgress(sourcePath string, pct float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if tr, ok := t.entries[sourcePath]; ok {
		tr.entry.Progress = pct
	}
}

// Get returns a copy of the entry, if that source is running.
func (t *Tracker) Get(sourcePath string) (Entry, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tr, ok := t.entries[sourcePath]
	if !ok {
		return Entry{}, false
	}
	return tr.entry, true
}

// Snapshot returns all running entries, sorted by source path so
// readers get deterministic frames.
func (t *Tracker) Snapshot() []Entry {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Entry, 0, len(t.entries))
	for _, tr := range t.entries {
		out = append(out, tr.entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SourcePath < out[j].SourcePath })
	return out
}

// Stop removes the entry and signals the encode to stop: the
// source-change cancel path (the watcher's onChange). Reports whether
// an encode was actually running.
func (t *Tracker) Stop(sourcePath string) bool {
	t.mu.Lock()
	tr, ok := t.entries[sourcePath]
	if ok {
		delete(t.entries, sourcePath)
	}
	t.mu.Unlock()
	if tr == nil {
		return false
	}
	tr.cancel()
	return true
}

// Cancel signals the encode to stop by operator command (the
// dashboard's Cancel). Unlike Stop it keeps the entry so the worker can
// read back the reason once the stream ends; the worker's deferred
// Finish removes it. Reports whether an encode was actually running.
func (t *Tracker) Cancel(sourcePath string) bool {
	t.mu.Lock()
	tr, ok := t.entries[sourcePath]
	if ok {
		tr.opCancelled = true
	}
	t.mu.Unlock()
	if !ok {
		return false
	}
	tr.cancel()
	return true
}

// OperatorCancelled reports whether the registered stop of this source
// was an operator Cancel rather than a source change. An absent entry
// (never started, already finished, or stopped by source change)
// reports false.
func (t *Tracker) OperatorCancelled(sourcePath string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	tr, ok := t.entries[sourcePath]
	return ok && tr.opCancelled
}
