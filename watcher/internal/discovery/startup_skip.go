package discovery

import (
	"log"
	"os"
	"path/filepath"
	"time"

	"handbrake-batch/watcher/internal/state"
)

// StartupCensusMarkerPath is the output-tree marker recording that
// SKIP_EXISTING_ON_START's census has run for this deployment
// (ADR 0009): the census is once per option activation, never once
// per restart. A dotfile, like the journal and the heartbeat —
// durable, tiny, human-readable. Deleting it re-arms the census
// deliberately.
func StartupCensusMarkerPath(outputDir string) string {
	return filepath.Join(outputDir, ".startup-skip.done")
}

// StartupCensusDue reports whether the census should run at this
// startup: only when the marker is absent. The marker's presence
// makes later restarts behave normally with the startup-skip sidecars
// doing the durable work.
func StartupCensusDue(outputDir string) bool {
	_, err := os.Stat(StartupCensusMarkerPath(outputDir))
	return os.IsNotExist(err)
}

// MarkStartupCensusDone records that the census ran. Its content is
// the completion time — diagnostics for the operator, nothing the
// watcher reads back.
func MarkStartupCensusDone(outputDir string) error {
	return os.WriteFile(StartupCensusMarkerPath(outputDir),
		[]byte(state.Now().Format(time.RFC3339)+"\n"), 0o644)
}

// OnStartupCensus classifies one file from the startup tree walk
// (ADR 0009), and is deliberately minimal: every file with durable
// state or a recorded completion defers to the normal stability flow,
// which restores or skips it exactly as it does today — the census
// never writes over evidence, never clobbers a hold, and never
// double-counts the oracle's telemetry. It marks only the files that
// would have started work at startup.
func (p *Planner) OnStartupCensus(sourcePath string) {
	rel := p.paths.Relative(sourcePath)

	// The output mapping guards first (ADR 0010), exactly as
	// OnStable: an unmappable file gets no sidecar, no queue entry,
	// no census mark — nothing about it may be written.
	if mapped, ok := p.paths.OutputRel(rel); !ok {
		log.Printf("refusing file at census: OUTPUT_MAPPINGS maps it outside the output tree: file=%s rel=%s mapped=%q — fix the rule or the filename",
			sourcePath, rel, mapped)
		return
	}
	final := p.paths.Final(rel)
	processing := p.paths.Processing(rel)

	info, statErr := os.Stat(sourcePath)
	if statErr != nil {
		return // vanished between the walk and now: nothing to decide
	}

	// Durable state is honored, never overridden (the operator's
	// rule): a held sidecar, a failure sidecar — whose restore
	// re-queues an unspent budget exactly as specified — or an
	// existing startup-skip record all defer to the normal flow.
	if _, err := os.Stat(state.SidecarPath(final)); err == nil {
		return
	}

	// A recorded completion is not work either, whatever shape it
	// takes: an output that exists with a matching journal entry is
	// the oracle's own skip; an output with no entry at all is the
	// inferred-completion branch's to record. Both defer — deferring
	// keeps each counting once. A journaled output whose source
	// changed *before* this startup is the exception — re-encoding
	// it is exactly the work the census exists to suppress, so it
	// falls through to be marked.
	if _, err := os.Stat(final); err == nil {
		rec, ok := p.journal.Get(final)
		if !ok {
			return // inferred-completion candidate: no work at startup
		}
		if rec.Matches(sourcePath, info.Size(), info.ModTime()) {
			return // the oracle's own skip: no work at startup
		}
	}

	// No durable state, no standing completion: this file would have
	// started work at startup. Mark it — the sidecar carries the skip
	// across restarts, the queue restores it into the blue list, and
	// Re-arm or a source change releases it (both clear the sidecar).
	if err := state.Save(state.SidecarPath(final), &state.FailureRecord{
		SourcePath:     sourcePath,
		StartupSkipped: true,
		LastFailed:     state.Now().Format(time.RFC3339),
	}); err != nil {
		log.Printf("warning: recording startup skip failed: file=%s err=%v", sourcePath, err)
		return
	}
	p.queue.RestoreStartupSkipped(sourcePath, processing, rel, "skipped at startup")
	log.Printf("startup skip: present at the census, not encoding (Re-arm or change the source to encode it): file=%s", sourcePath)
}
