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
	if strings.Contains(path, "/.inprogress/") {
		return true
	}
	return false
}

// Poller watches an input directory recursively and reports candidate files
// once they are stable (size + mtime unchanged for stabilitySeconds). It uses
// fsnotify when available and falls back to pure polling.
type Poller struct {
	inputDir         string
	stabilitySeconds int
	onCandidate      func(path string)
	mu               sync.Mutex
	pending          map[string]*pendingFile // keyed by path
	stop             chan struct{}
}

type pendingFile struct {
	path       string
	lastSize   int64
	lastMod    time.Time
	stableAt   time.Time // when size+mtime last became stable
}

// New creates a Poller for inputDir.
func New(inputDir string, stabilitySeconds int) *Poller {
	return &Poller{
		inputDir:         inputDir,
		stabilitySeconds: stabilitySeconds,
		pending:          make(map[string]*pendingFile),
		stop:             make(chan struct{}),
	}
}

// ScanExisting walks inputDir and enqueues all existing media files as
// candidates. The caller's onCandidate function is invoked for each file
// that passes the ignore filter.
func (p *Poller) ScanExisting(onCandidate func(path string)) error {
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
		p.track(path, info.Size(), info.ModTime())
		return nil
	})
}

// Run starts the watch loop. It blocks until ctx is cancelled. It uses
// fsnotify to watch for new/changed files, falling back to polling every
// pollInterval if fsnotify setup fails.
func (p *Poller) Run(ctx context.Context, onCandidate func(string), pollInterval time.Duration) error {
	// First scan existing files.
	p.mu.Lock()
	p.onCandidate = onCandidate
	cb := p.onCandidate
	p.mu.Unlock()
	if cb != nil {
		if err := p.ScanExisting(cb); err != nil {
			log.Printf("initial scan failed: %v", err)
		}
	}

	// Try fsnotify.
	watcher, err := fsnotify.NewWatcher()
	if err == nil {
		defer watcher.Close()
		if err := watcher.Add(p.inputDir); err == nil {
			log.Printf("watching with fsnotify: dir=%s", p.inputDir)
			p.runFSNotify(ctx, watcher, cb)
			return nil
		}
		log.Printf("fsnotify watch failed, falling back to polling: %v", err)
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

// handleEvent records a filesystem event for debouncing.
func (p *Poller) handleEvent(event fsnotify.Event) {
	if event.Op&fsnotify.Create == 0 && event.Op&fsnotify.Write == 0 && event.Op&fsnotify.Rename == 0 {
		return
	}
	path := event.Name
	if IsIgnored(path) || !isMediaFile(path) {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	if info.IsDir() {
		return
	}
	p.track(path, info.Size(), info.ModTime())
}

// flushStable checks pending files and calls onCandidate for those whose
// size and mtime have been stable for the full stability window.
func (p *Poller) flushStable(cb func(string)) {
	if cb == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	now := time.Now()
	for path, pf := range p.pending {
		if now.Sub(pf.stableAt) >= time.Duration(p.stabilitySeconds)*time.Second {
			delete(p.pending, path)
			cb(path)
		}
	}
}

// track records or updates a pending file's size/mtime. If the size or mtime
// changed since the last observation, the stability timer restarts.
func (p *Poller) track(path string, size int64, modTime time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()

	existing, ok := p.pending[path]
	if !ok {
		p.pending[path] = &pendingFile{
			path:     path,
			lastSize: size,
			lastMod:  modTime,
			stableAt: time.Now(),
		}
		return
	}

	if existing.lastSize != size || existing.lastMod != modTime {
		existing.lastSize = size
		existing.lastMod = modTime
		existing.stableAt = time.Now()
	}
}

// runPolling falls back to periodically re-scanning the input directory.
func (p *Poller) runPolling(ctx context.Context, pollInterval time.Duration, cb func(string)) error {
	log.Printf("watching via polling: interval=%v dir=%s", pollInterval, p.inputDir)
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			filepath.Walk(p.inputDir, func(path string, info os.FileInfo, err error) error {
				if err != nil || info.IsDir() || IsIgnored(path) || !isMediaFile(path) {
					return nil
				}
				p.track(path, info.Size(), info.ModTime())
				return nil
			})
			p.flushStable(cb)
		}
	}
}

// isMediaFile checks for supported extensions.
func isMediaFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".mkv" || ext == ".mp4" || ext == ".m4v"
}
