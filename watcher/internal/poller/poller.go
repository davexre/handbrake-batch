package poller

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// IgnorePatterns are filename prefixes/suffixes that are never enqueued.
var IgnorePatterns = []string{
	".part",
	".tmp",
	".crdownload",
}

// IsIgnored reports whether a path should be skipped based on its name.
func IsIgnored(path string) bool {
	base := filepath.Base(path)
	if strings.HasPrefix(base, ".") {
		return true
	}
	for _, pat := range IgnorePatterns {
		if strings.HasSuffix(base, pat) {
			return true
		}
	}
	if strings.Contains(path, "/.processing/") {
		return true
	}
	return false
}

// Poller watches an input directory recursively and reports candidate files
// once they are stable (size + mtime unchanged for stabilitySeconds). It uses
// fsnotify when available and falls back to pure polling.
//
// onCandidate is invoked when a file becomes stable for the first time or
// re-stabilizes after a change (i.e. it (re-)enters the encode queue).
// onChange is invoked when a file that has already been enqueued changes
// size/mtime — for example, Sonarr replacing a file with a higher-quality
// encode while it is being processed. The watcher uses onChange to signal
// the in-flight encode to stop.
type Poller struct {
	inputDir         string
	stabilitySeconds int
	onCandidate      func(path string) // file (re-)stable -> (re-)enqueue
	onChange         func(path string) // enqueued file changed -> cancel in-flight encode
	onTick           func()            // called once per polling-loop iteration; used to refresh the heartbeat
	mu               sync.Mutex
	pending          map[string]*pendingFile // keyed by path
	stop             chan struct{}
	debug            bool // debug logging, passed in from config (the DEBUG_LOGGING key, ADR 0013)
}

// debugf logs only when debug logging is enabled.
func (p *Poller) debugf(format string, args ...any) {
	if p.debug {
		log.Printf(format, args...)
	}
}

type pendingFile struct {
	path     string
	lastSize int64
	lastMod  time.Time
	stableAt time.Time // when size+mtime last became stable
	enqueued bool      // onCandidate has been called for this stability cycle
}

// New creates a Poller for inputDir. onChange reports changes to files that
// have already been enqueued (used to cancel in-flight encodes). onTick, if
// non-nil, is invoked once per polling-loop iteration; the watcher uses it to
// refresh the heartbeat file so its freshness proves the discovery pipeline
// (not just the process) is alive.
// debug enables the poller's verbose logging — the config.json
// DEBUG_LOGGING key, passed in by the watcher: the poller no longer
// reads the environment itself (ADR 0013).
func New(inputDir string, stabilitySeconds int, debug bool, onChange func(string), onTick func()) *Poller {
	return &Poller{
		inputDir:         inputDir,
		stabilitySeconds: stabilitySeconds,
		onChange:         onChange,
		onTick:           onTick,
		pending:          make(map[string]*pendingFile),
		stop:             make(chan struct{}),
		debug:            debug,
	}
}

// touchHeartbeat invokes the onTick callback under lock if it is set.
func (p *Poller) touchHeartbeat() {
	p.mu.Lock()
	onTick := p.onTick
	p.mu.Unlock()
	if onTick != nil {
		onTick()
	}
}

// Awaiting returns the sources currently inside their stability
// window, with the time their size+mtime last changed — the clock the
// dashboard counts down to the second (issue #18). A source becomes
// eligible for the queue STABILITY_SECONDS after that time; the
// transition to Queued happens when this poller releases it, so the
// section and the queue never disagree for long. Includes every
// unenqueued pending file genuinely inside its window: mid-copy
// arrivals, sources changed since their last encode, and files renamed
// into place (which fire no change mark at all). Entries whose window
// already elapsed are excluded (issue #25): the flush's reporting lag
// is not a stability state, and at startup a long-unchanged file whose
// mtime predates the window is already eligible — completed files
// never pass through the section.
func (p *Poller) Awaiting() map[string]time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	window := time.Duration(p.stabilitySeconds) * time.Second
	out := make(map[string]time.Time, len(p.pending))
	for path, pf := range p.pending {
		if !pf.enqueued && now.Sub(pf.stableAt) < window {
			out[path] = pf.stableAt
		}
	}
	return out
}

// ScanExisting walks inputDir and enqueues all existing media files as
// candidates. The caller's onCandidate function is invoked for each file
// that passes the ignore filter. onStartup, when non-nil, is invoked
// synchronously for each walked file instead — the startup census sink
// (ADR 0009); the caller decides which sink a walk uses, and the
// poller never learns what the sink does with the paths.
func (p *Poller) ScanExisting(onCandidate func(path string), onStartup func(path string)) error {
	p.mu.Lock()
	p.onCandidate = onCandidate
	p.mu.Unlock()

	return filepath.Walk(p.inputDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if info.IsDir() {
			return nil
		}
		if IsIgnored(path) {
			return nil
		}
		if !isMediaFile(path) {
			return nil
		}
		if onStartup != nil {
			onStartup(path)
		}
		p.track(path, info.Size(), info.ModTime())
		return nil
	})
}

// Run starts the watch loop. It blocks until ctx is cancelled. It uses
// fsnotify to watch for new/changed files, falling back to polling every
// pollInterval if fsnotify setup fails.
//
// onStartup, when non-nil, receives every file from the initial tree
// walk synchronously — the startup census sink (ADR 0009) — and
// onStartupDone fires once that walk has finished, so the caller can
// record that the census ran. Both are nil in normal operation; the
// poller itself stays free of census policy.
func (p *Poller) Run(ctx context.Context, onCandidate func(string), onStartup func(string), onStartupDone func(), pollInterval time.Duration) error {
	// First scan existing files.
	p.mu.Lock()
	p.onCandidate = onCandidate
	cb := p.onCandidate
	p.mu.Unlock()
	if cb != nil {
		if err := p.ScanExisting(cb, onStartup); err != nil {
			log.Printf("initial scan failed: %v", err)
		}
	}
	if onStartupDone != nil {
		onStartupDone()
	}

	// Try fsnotify.
	watcher, err := fsnotify.NewWatcher()
	if err == nil {
		defer watcher.Close()
		// The Add error gets its own name deliberately: the first
		// draft shadowed it with the if-statement's err and the
		// fallback log printed the outer (nil) error — every
		// read-only-mount deployment logged "<nil>" instead of the
		// actual Add failure.
		addErr := watcher.Add(p.inputDir)
		if addErr == nil {
			log.Printf("watching with fsnotify: dir=%s", p.inputDir)
			// Run fsnotify for low-latency event delivery, with polling as a
			// concurrent safety net. On Linux (notably Docker overlayfs with
			// read-only bind mounts) fsnotify can register a watch successfully
			// yet silently stop delivering inotify events; polling guarantees
			// new files are still discovered within pollInterval.
			go p.runFSNotify(ctx, watcher, cb)
			return p.runPolling(ctx, pollInterval, cb)
		}
		log.Printf("fsnotify watch failed, falling back to polling: %v", addErr)
	} else {
		log.Printf("fsnotify unavailable, falling back to polling: %v", err)
	}

	return p.runPolling(ctx, pollInterval, cb)
}

// runFSNotify watches via fsnotify and debounces rapid writes.
func (p *Poller) runFSNotify(ctx context.Context, watcher *fsnotify.Watcher, cb func(string)) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			p.flushStable(cb)
		case event, ok := <-watcher.Events:
			if !ok {
				return nil
			}
			p.handleEvent(event)
		case err, ok := <-watcher.Errors:
			if !ok {
				return nil
			}
			log.Printf("fsnotify error: %v", err)
		}
	}
}

// handleEvent records a filesystem event for debouncing. If the event is a
// change to a file that has already been enqueued, onChange is fired so the
// watcher can stop any in-flight encode of that file.
func (p *Poller) handleEvent(event fsnotify.Event) {
	if event.Op&fsnotify.Create == 0 && event.Op&fsnotify.Write == 0 && event.Op&fsnotify.Rename == 0 {
		return
	}
	path := event.Name
	if IsIgnored(path) || !isMediaFile(path) {
		return
	}
	p.debugf("fsnotify event: op=%v path=%s", event.Op, path)
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	if info.IsDir() {
		return
	}
	if p.track(path, info.Size(), info.ModTime()) {
		p.mu.Lock()
		onChange := p.onChange
		p.mu.Unlock()
		if onChange != nil {
			onChange(path)
		}
	}
}

// flushStable checks pending files and calls onCandidate for those whose
// size and mtime have been stable for the full stability window and that have
// not already been enqueued for this stability cycle. This allows a file that
// changed mid-encode to be re-enqueued once it re-stabilizes.
func (p *Poller) flushStable(cb func(string)) {
	if cb == nil {
		return
	}
	p.mu.Lock()
	now := time.Now()
	var ready []string
	for path, pf := range p.pending {
		if pf.enqueued {
			continue
		}
		if now.Sub(pf.stableAt) >= time.Duration(p.stabilitySeconds)*time.Second {
			pf.enqueued = true
			ready = append(ready, path)
			// "Reporting", not "enqueuing": the poller hands a stable
			// file to the planner, and the planner owns the decision —
			// a startup skip, a journal skip, or a held restore all
			// report without anything entering the encode queue, and
			// the old wording read like a contradiction one line after
			// the census marked the same file "not encoding" (issue
			// #38 soak feedback).
			p.debugf("file stabilized, reporting to planner: path=%s", path)
		}
	}
	p.mu.Unlock()

	for _, path := range ready {
		cb(path)
	}
}

// track records or updates a pending file's size/mtime. If the size or mtime
// changed since the last observation, the stability timer restarts and true is
// returned (signalling the file changed).
func (p *Poller) track(path string, size int64, modTime time.Time) (changed bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	existing, ok := p.pending[path]
	if !ok {
		// First observation adopts the file's own stability record:
		// its mtime is when it last changed (issue #25). A file that
		// has been sitting unchanged for days is already stable —
		// stamping a fresh window on it made startup park the whole
		// library in the awaiting section and delayed the first report
		// by a phantom window. Zero or future mtimes (broken metadata)
		// fall back to now: the clock must never start in the future
		// and must not predate observation by accident.
		stableAt := modTime
		if stableAt.IsZero() || stableAt.After(time.Now()) {
			stableAt = time.Now()
		}
		p.pending[path] = &pendingFile{
			path:     path,
			lastSize: size,
			lastMod:  modTime,
			stableAt: stableAt,
			enqueued: false,
		}
		return false
	}

	if existing.lastSize != size || existing.lastMod != modTime {
		existing.lastSize = size
		existing.lastMod = modTime
		existing.stableAt = time.Now()
		existing.enqueued = false
		p.debugf("stability timer restarted (file still changing): path=%s size=%d mod=%v", path, size, modTime)
		return true
	}
	return false
}

// runPolling falls back to periodically re-scanning the input directory.
func (p *Poller) runPolling(ctx context.Context, pollInterval time.Duration, cb func(string)) error {
	log.Printf("watching via polling: interval=%v dir=%s", pollInterval, p.inputDir)
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	// Touch once immediately so the heartbeat exists from startup; then once
	// per iteration below. The heartbeat's freshness therefore proves this
	// loop is running: if it stalls, the docker healthcheck goes unhealthy.
	p.touchHeartbeat()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			p.touchHeartbeat()
			var changed []string
			filepath.Walk(p.inputDir, func(path string, info os.FileInfo, err error) error {
				if err != nil || info.IsDir() || IsIgnored(path) || !isMediaFile(path) {
					return nil
				}
				if p.track(path, info.Size(), info.ModTime()) {
					changed = append(changed, path)
					p.debugf("poll detected change: path=%s", path)
				}
				return nil
			})
			p.mu.Lock()
			onChange := p.onChange
			p.mu.Unlock()
			for _, path := range changed {
				if onChange != nil {
					onChange(path)
				}
			}
			p.flushStable(cb)
		}
	}
}

// isMediaFile checks for supported extensions.
func isMediaFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".mkv" || ext == ".mp4" || ext == ".m4v"
}
