// Package discovery owns the durable-state decision tree of
// docs/adr/0002: what happens to a file the poller reports as stable.
// Every stable file is classified exactly once per report —
//
//	held        a held sidecar (ADR 0004) → restore as parked and stop:
//	            the operator said "do not encode this until I say," and
//	            no skip, re-arm, or budget rule may release it; only an
//	            explicit Re-arm does
//	skip        final output exists and the journal's recorded source
//	            fingerprint matches → already encoded, do nothing
//	inferred    final output exists but no journal entry (encoded before
//	            the journal existed) → record an inferred completion and
//	            skip once; its next encode upgrades the entry to witnessed
//	restore     a .failed sidecar exists → re-enter the queue with the
//	            recorded attempt budget, or parked if it is spent
//	re-arm      the source changed since the job was last seen — via the
//	            poller's change report or a journal fingerprint mismatch
//	            (an upgrade that landed while the watcher was down) →
//	            fresh encode, fresh budget, sidecar cleared
//	fresh       none of the above → enqueue as a new job
//
// The planner is the single seam between the poller and the queue; the
// queue never learns about the filesystem, and the poller never learns
// about durability.
package discovery

import (
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"handbrake-batch/watcher/internal/journal"
	"handbrake-batch/watcher/internal/queue"
	"handbrake-batch/watcher/internal/state"
)

// Planner applies the durable-state rules for one watched input tree.
// The zero value is not usable; call New.
type Planner struct {
	inputDir      string
	outputDir     string
	processingDir string
	maxAttempts   int
	journal       *journal.Journal
	queue         *queue.Queue

	mu     sync.Mutex
	rearms map[string]bool // source paths whose next stable report re-arms

	// skips counts oracle skips since process start (both the
	// fingerprint match and the inferred-completion branch) for the
	// dashboard's metrics (ADR 0003). Runtime telemetry, deliberately
	// not durable: restart re-evaluates the tree and re-counts.
	skips atomic.Int64
}

// New creates a Planner. inputDir/outputDir/processingDir mirror the
// watcher config; maxAttempts is the job failure budget; jrnl is the
// completion journal; q is the shared job queue.
func New(inputDir, outputDir, processingDir string, maxAttempts int, jrnl *journal.Journal, q *queue.Queue) *Planner {
	return &Planner{
		inputDir:      inputDir,
		outputDir:     outputDir,
		processingDir: processingDir,
		maxAttempts:   maxAttempts,
		journal:       jrnl,
		queue:         q,
		rearms:        make(map[string]bool),
	}
}

// RelativePath maps a source path back to its input-relative form
// ("Show/movie.mkv"). Shared by the planner and the HTTP API (ADR 0003);
// an un-derivable path is returned as-is, mirroring the planner's
// historical fallback.
func RelativePath(inputDir, sourcePath string) string {
	rel, err := filepath.Rel(inputDir, sourcePath)
	if err != nil {
		return sourcePath
	}
	return rel
}

// OutputName maps an input-relative path to its mirrored output name by
// replacing the extension with .m4v ("Show/movie.mkv" →
// "Show/movie.m4v"). Shared with the watcher so the staging path, final
// path, and journal keys can never drift apart.
func OutputName(rel string) string {
	return strings.TrimSuffix(rel, filepath.Ext(rel)) + ".m4v"
}

// FinalOutputPath maps an input-relative path to its mirrored final
// output path — the atomic-publish destination, and the base for the
// sidecar and journal keys. Shared by the planner, the worker, and the
// HTTP API (ADR 0003) so the final path is derived in exactly one
// place.
func FinalOutputPath(outputDir, rel string) string {
	return filepath.Join(outputDir, OutputName(rel))
}

// ProcessingOutputPath maps an input-relative path to its .processing
// staging path — where HandBrakeCLI writes before the atomic move, and
// the output path a job carries through the queue.
func ProcessingOutputPath(processingDir, rel string) string {
	return filepath.Join(processingDir, OutputName(rel))
}

// OnChange records that a source file changed on disk. Its next stable
// report re-arms the job: a fresh encode with a fresh attempt budget
// (GLOSSARY: re-arm). The poller calls this for every observed change of
// a tracked media file; the watcher additionally uses the same event to
// stop any in-flight encode of the file.
func (p *Planner) OnChange(sourcePath string) {
	p.mu.Lock()
	p.rearms[sourcePath] = true
	p.mu.Unlock()
}

// takeRearm consumes a pending re-arm mark, if any.
func (p *Planner) takeRearm(sourcePath string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.rearms[sourcePath] {
		delete(p.rearms, sourcePath)
		return true
	}
	return false
}

// SkipCount returns the number of files the skip oracle has passed over
// since process start — the dashboard's skipped metric (ADR 0003).
func (p *Planner) SkipCount() int64 {
	return p.skips.Load()
}

// PendingRearms returns the source paths with an unconsumed re-arm
// mark: a change was observed and the file will enter the queue once
// it re-stabilizes. The mark mechanism is uniform — a first-time copy
// still growing into the input tree fires the same change reports as a
// Sonarr quality upgrade — so the dashboard shows these under the
// broader name "awaiting stability" (issue #17); the mark itself stays
// a re-arm: the next stable report re-enqueues with a fresh budget.
// The watcher's "will process once stable" promise used to be
// console-log-only, and the file vanished from the UI between the
// observation and its enqueue.
//
// A mark whose source has vanished is consumed here instead of listed:
// nothing can ever report a vanished file stable again, and a file
// recreated at the same path re-marks itself via the poller's change
// event. This also bounds the rearm map, which previously kept one
// dead entry per mid-watch deletion.
func (p *Planner) PendingRearms() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []string{}
	for source := range p.rearms {
		if _, err := os.Stat(source); err != nil {
			delete(p.rearms, source)
			log.Printf("dropping re-arm mark for vanished source: file=%s", source)
			continue
		}
		out = append(out, source)
	}
	sort.Strings(out)
	return out
}

// OnStable applies the durable-state decision tree to one stable file
// and enqueues, restores, re-arms, or skips it accordingly.
func (p *Planner) OnStable(sourcePath string) {
	rel := RelativePath(p.inputDir, sourcePath)
	final := FinalOutputPath(p.outputDir, rel)
	processing := ProcessingOutputPath(p.processingDir, rel)

	rearm := p.takeRearm(sourcePath)

	info, statErr := os.Stat(sourcePath)
	if statErr != nil {
		// Vanished between the poller's report and now. Nothing to
		// decide; the poller re-reports if it returns changed.
		return
	}

	// A hold outranks every rediscovery rule (ADR 0004). Checked before
	// the skip oracle, the re-arm branch, and the budget restore —
	// either of which would otherwise release the job — because a
	// changed source (e.g. a Sonarr quality upgrade, even one landing
	// while the watcher was down and mismatching the journal) is
	// exactly the surprise a hold gates. Restore as parked regardless
	// of budget; only the explicit Re-arm command clears this sidecar,
	// flag and all.
	if rec, err := state.Load(state.SidecarPath(final)); err == nil && rec.Held {
		p.queue.RestoreHeld(sourcePath, processing, rel, rec.Attempts, rec.LastError)
		log.Printf("restored held job (an explicit Re-arm releases it): file=%s attempts=%d", sourcePath, rec.Attempts)
		return
	}

	// Skip oracle: a final output that exists is authoritative, if the
	// journal can vouch that the source is unchanged since its encode.
	if _, err := os.Stat(final); err == nil {
		rec, ok := p.journal.Get(final)
		switch {
		case ok && rec.Matches(sourcePath, info.Size(), info.ModTime()):
			p.skips.Add(1)
			log.Printf("skip: output exists and source unchanged since its encode: file=%s output=%s",
				sourcePath, final)
			return
		case !ok:
			// The output predates the journal (ADR 0002 inferred
			// completion): nothing can contradict the current source
			// state, so record it and skip once. The entry becomes a
			// witnessed completion on this file's next encode.
			if err := p.journal.Append(journal.Record{
				SourcePath:    sourcePath,
				OutputPath:    final,
				SourceSize:    info.Size(),
				SourceModTime: info.ModTime(),
				Witnessed:     false,
			}); err != nil {
				log.Printf("warning: recording inferred completion failed: file=%s err=%v", sourcePath, err)
			}
			p.skips.Add(1)
			log.Printf("skip: output predates journal, recording inferred completion: file=%s output=%s",
				sourcePath, final)
			return
		default:
			// Fingerprint mismatch: the source changed since its last
			// encode — e.g. a Sonarr quality upgrade, possibly while the
			// watcher was down, in which case no change report ever
			// fired. Re-encode the newer file with a fresh budget.
			log.Printf("re-encode: source changed since its recorded encode: file=%s output=%s", sourcePath, final)
			rearm = true
		}
	}

	if rearm {
		// No failure record survives against the new source: re-arm
		// clears the sidecar alongside the attempt budget.
		if err := state.Remove(state.SidecarPath(final)); err != nil {
			log.Printf("warning: clearing sidecar on re-arm failed: file=%s err=%v", sourcePath, err)
		}
		p.queue.Enqueue(sourcePath, processing, rel, true)
		return
	}

	// Sidecar restore (ADR 0002): a job that failed in a previous run
	// keeps its attempt budget; a spent budget stays parked. Backoff
	// timers start fresh after a restart by design.
	sidecar := state.SidecarPath(final)
	if rec, err := state.Load(sidecar); err == nil {
		p.queue.RestoreFailed(sourcePath, processing, rel, rec.Attempts, rec.LastError, p.maxAttempts)
		if rec.Attempts >= p.maxAttempts {
			log.Printf("restored parked job: file=%s attempts=%d last_error=%q", sourcePath, rec.Attempts, rec.LastError)
		} else {
			log.Printf("restored failed job: file=%s attempts=%d", sourcePath, rec.Attempts)
		}
		return
	} else if !os.IsNotExist(err) {
		log.Printf("warning: unreadable sidecar treated as absent: file=%s err=%v", sourcePath, err)
	}

	p.queue.Enqueue(sourcePath, processing, rel, false)
}
