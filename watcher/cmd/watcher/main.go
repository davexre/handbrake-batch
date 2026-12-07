package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"handbrake-batch/watcher/internal/api"
	"handbrake-batch/watcher/internal/config"
	"handbrake-batch/watcher/internal/discovery"
	"handbrake-batch/watcher/internal/encode"
	"handbrake-batch/watcher/internal/inflight"
	"handbrake-batch/watcher/internal/journal"
	"handbrake-batch/watcher/internal/poller"
	"handbrake-batch/watcher/internal/queue"
	"handbrake-batch/watcher/internal/state"
)

// builtinPresetFile is the default preset baked into the image: the
// Dockerfile COPYs the repo's default-preset.json here, and the
// watcher falls back to it when a deployment mounts no preset file —
// a bare `docker compose up` encodes with the shipped default instead
// of crash-looping on a missing config (the operator's 2026-12-04
// decision, after the manual-copy step bit twice). A mounted file is
// always authoritative; only absence falls back.
// TestBuiltinPresetPathMatchesDockerfile pins this path against the
// Dockerfile so the two files cannot drift apart.
const builtinPresetFile = "/app/default-preset.json"

var (
	inputDir  = flag.String("input-dir", "", "watched source folder (overrides INPUT_DIR)")
	outputDir = flag.String("output-dir", "", "published output folder (overrides OUTPUT_DIR)")
	dryRun    = flag.Bool("dry-run", false, "show commands without encoding")
)

// buildVersion identifies the watcher build. Bump it alongside behavior
// changes: the startup log line shows it, so `docker compose logs` always
// reveals which code the container is actually running (the image is only
// refreshed on an explicit `docker compose build` / `up --build`).
const buildVersion = "2026-12-06-output-mapping"

func main() {
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}
	if *inputDir != "" {
		cfg.InputDir = *inputDir
	}
	if *outputDir != "" {
		cfg.OutputDir = *outputDir
	}
	if *dryRun {
		cfg.DryRun = true
	}

	// A preset HandBrakeCLI cannot load is a broken deployment, not a
	// per-file failure: every encode would exit before starting and
	// burn the whole tree's attempt budgets while restarts keep
	// re-arming the doomed jobs. Refuse to start, like a bad config
	// (the operator's decision after the 2026-12-04 soak incident;
	// ADR 0008). Audio-slot translation failures are deliberately not
	// fatal — those encodes still run, under warn-and-encode-anyway.
	presetFile := resolvePresetFile(cfg.PresetFile, builtinPresetFile)
	if err := encode.VerifyPreset(presetFile, cfg.PresetName); err != nil {
		log.Fatalf("HandBrakeCLI cannot load the preset: %v — fix the preset file/name (config PRESET_FILE/PRESET_NAME) and restart", err)
	}

	// The output mapping (ADR 0010): ordered regex rules from
	// config.json rewriting input-relative paths into the output
	// tree's structure. A rule that won't compile is a broken
	// deployment, not a per-file failure — every encode would carry a
	// path the operator never meant — so refuse to start, naming the
	// rule (the preset-gate precedent, ADR 0008).
	mapping, err := discovery.NewOutputMapping(cfg.OutputMappings)
	if err != nil {
		log.Fatalf("OUTPUT_MAPPINGS is not usable: %v — fix /config/config.json and restart", err)
	}

	log.Printf("starting handbrake-batch watcher: build=%s input=%s output=%s preset=%s max_jobs=%d stability_sec=%d max_attempts=%d api_port=%d",
		buildVersion, cfg.InputDir, cfg.OutputDir, presetFile, cfg.MaxJobs, cfg.StabilitySec, cfg.MaxAttempts, cfg.APIPort)

	// hbbatch set umask 002 so created files stayed group-writable, matching
	// the 0o775 directory permissions used throughout. The watcher inherits
	// that contract now that the transcoder runs in-process.
	syscall.Umask(0o002)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	q := queue.NewQueue()
	enc := encode.NewEncoder(
		cfg.HandBrake, cfg.FFProbe, presetFile, cfg.PresetName, cfg.DryRun,
	)

	// The completion journal is the skip oracle's store (ADR 0002): an
	// append-only JSONL at <output>/.history.jsonl recording each source's
	// size+mtime at encode time. A watcher that cannot read it would
	// silently re-encode the whole library on every restart — the exact
	// drift this workstream exists to kill — so fail loudly instead.
	jrnl, err := journal.Open(filepath.Join(cfg.OutputDir, ".history.jsonl"), cfg.HistoryMaxEntries)
	if err != nil {
		log.Fatalf("failed to open completion journal: %v", err)
	}

	// Paths used during encoding.
	// HandBrakeCLI writes to /output/.processing/<mirrored-path> so that the
	// final /output/<mirrored-path> is only populated after a successful
	// encode.
	processingDir := filepath.Join(cfg.OutputDir, ".processing")

	// Ensure the processing directory exists (create it if absent).
	// Use 0o775 to ensure group write permission, per the umask 002 contract
	// inherited from the original hbbatch script.
	if err := os.MkdirAll(processingDir, 0o775); err != nil {
		log.Printf("warning: failed to create processing dir %s: %v", processingDir, err)
	}

	// Paths owns every input/output derivation (ADR 0010): the
	// planner, the census, the API command handlers, and the worker
	// all hold this one instance, so where a file lands can never be
	// derived two ways. The mapping attaches before anything reads a
	// path — rules are process-lifetime config.
	paths := discovery.NewPaths(cfg.InputDir, cfg.OutputDir, processingDir)
	paths.SetMapping(mapping)
	if !mapping.Empty() {
		log.Printf("output mapping active (ADR 0010): first match wins, unmatched paths mirror: rules=%d", len(mapping.Describe()))
		for _, rule := range mapping.Describe() {
			log.Printf("  OUTPUT_MAPPINGS: %s", rule)
		}
	}

	// The planner owns the durable-state decision tree for each stable
	// file (ADR 0002): skip via the journal oracle, inferred completion
	// for pre-journal outputs, sidecar restore with the attempt budget,
	// or re-arm on source change. It is the single seam between the
	// poller and the queue — neither knows about the other's state.
	planner := discovery.New(paths, cfg.MaxAttempts, jrnl, q)

	// inflight tracks encodes currently running so that a source-file
	// change (e.g. a Sonarr quality upgrade replacing the file mid-encode)
	// can signal the in-flight HandBrake process to stop — and, since ADR
	// 0003, so the HTTP API can show live progress and cancel by command.
	tracker := inflight.New()

	// onChange fires when an enqueued file changes on disk. The change
	// re-arms the job — fresh encode, fresh attempt budget, sidecar
	// cleared — once the file re-stabilizes. If the file is currently
	// being encoded, also signal the encode to stop; the worker then
	// cleans up partial output and the poller re-enqueues the file once
	// it re-stabilizes.
	onChange := func(path string) {
		planner.OnChange(path)
		if tracker.Stop(path) {
			log.Printf("source file changed mid-encode, signalling stop: %s", path)
		}
	}

	var wg sync.WaitGroup
	workerStop := make(chan struct{})

	// Start worker pool.
	for i := 0; i < cfg.MaxJobs; i++ {
		wg.Add(1)
		go worker(i, q, enc, cfg, paths, workerStop, &wg, tracker, jrnl)
	}

	heartbeatPath := filepath.Join(cfg.OutputDir, ".heartbeat")
	// The heartbeat is refreshed by the poller's polling loop each iteration
	// (see poller.Run), so its freshness proves the discovery pipeline is
	// alive — the docker healthcheck fails if it goes stale.
	touchHeartbeat := func() {
		if err := os.WriteFile(heartbeatPath, []byte(time.Now().Format(time.RFC3339)), 0o644); err != nil {
			log.Printf("warning: failed to write heartbeat: %v", err)
		}
	}

	// Run the poller. It reports each stable file to the planner, which
	// owns the durable-state decision (skip, restore, re-arm, or enqueue
	// into the shared queue for the worker pool). Its stability clock is
	// also the dashboard's awaiting-stability surface (issue #18): the
	// poller owns the window, so it owns the countdown.
	p := poller.New(cfg.InputDir, cfg.StabilitySec, onChange, touchHeartbeat)

	// The dashboard and HTTP API (ADR 0003): stdlib net/http composing
	// the owning packages — queue, journal, tracker, planner, poller.
	// It is an observer with commands attached, never on the encode
	// path: a port conflict or a client bug logs and leaves encoding
	// untouched. There is no auth by decision; the LAN is the trust
	// boundary.
	apiSrv := &http.Server{
		Addr: fmt.Sprintf(":%d", cfg.APIPort),
		Handler: api.New(api.Deps{
			Queue:        q,
			Journal:      jrnl,
			Inflight:     tracker,
			Planner:      planner,
			Poller:       p,
			StabilitySec:  cfg.StabilitySec,
			Paths:        paths,
		}).Handler(),
	}
	go func() {
		log.Printf("dashboard listening on %s (no auth — LAN-only, ADR 0003)", apiSrv.Addr)
		if err := apiSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("warning: dashboard server exited, encoding continues: %v", err)
		}
	}()

	// The startup-skip census (ADR 0009): at the first startup with
	// SKIP_EXISTING_ON_START active — the marker in the output tree
	// records whether it has run — every file the initial walk finds
	// is classified by the planner. Files with durable state or a
	// recorded completion defer to the normal flow; only files that
	// would have started work at startup get the startup-skip sidecar.
	// The marker is written once the walk finishes, so the census runs
	// once per option activation, never again on restarts.
	var startupSink func(string)
	var startupDone func()
	if cfg.SkipExistingOnStart && discovery.StartupCensusDue(cfg.OutputDir) {
		log.Printf("startup census active (SKIP_EXISTING_ON_START): files present in the input tree at this moment will be recorded as skipped at startup (ADR 0009)")
		startupSink = planner.OnStartupCensus
		startupDone = func() {
			if err := discovery.MarkStartupCensusDone(cfg.OutputDir); err != nil {
				log.Printf("warning: writing the startup-census marker failed — the census will run again at the next startup: %v", err)
			}
		}
	}

	pollerDone := make(chan error, 1)
	go func() {
		pollerDone <- p.Run(ctx, planner.OnStable, startupSink, startupDone, cfg.PollInterval)
	}()

	// Wait for shutdown signal.
	<-ctx.Done()
	log.Printf("shutdown signal received, stopping workers")
	close(workerStop)

	// Let in-flight encodes finish up to ShutdownGrace, then force-stop.
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(cfg.ShutdownGrace):
		log.Printf("shutdown grace exceeded, forcing stop")
	}

	// The dashboard is an observer: stop it after the encode drain (an
	// operator can watch the drain live until then) and never let its
	// shutdown hold the process — a bounded timeout closes the SSE
	// connections.
	apiShutdownCtx, cancelAPIShutdown := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelAPIShutdown()
	if err := apiSrv.Shutdown(apiShutdownCtx); err != nil {
		log.Printf("warning: dashboard shutdown: %v", err)
	}

	if err := <-pollerDone; err != nil && err != context.Canceled {
		log.Printf("poller exited with error: %v", err)
	}
	log.Printf("watcher stopped")
}

// resolvePresetFile picks the preset file the watcher will actually
// use: the configured path when it exists on disk, the image's
// built-in default when the configured path is absent. Absence is the
// only fallback trigger — a file that exists but cannot be read or
// parsed is the operator speaking, and the startup gate refuses on it
// rather than silently substituting the default.
func resolvePresetFile(configured, builtin string) string {
	if _, err := os.Stat(configured); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return configured
	}
	if _, err := os.Stat(builtin); err == nil {
		log.Printf("preset file %s not mounted; using the image's built-in default preset: %s", configured, builtin)
		return builtin
	}
	return configured // neither exists: the startup gate refuses, naming the configured path
}

// worker dequeues jobs and encodes them in a loop until stop is closed.
func worker(id int, q *queue.Queue, enc *encode.Encoder, cfg *config.Config, paths *discovery.Paths, stop <-chan struct{}, wg *sync.WaitGroup, tracker *inflight.Tracker, jrnl *journal.Journal) {
	defer wg.Done()
	log.Printf("worker started: id=%d", id)

	for {
		select {
		case <-stop:
			log.Printf("worker stopping: id=%d", id)
			return
		default:
		}

		job := q.Dequeue()
		if job == nil {
			time.Sleep(250 * time.Millisecond)
			continue
		}

		runJob(id, q, enc, cfg, paths, stop, job, tracker, jrnl)
	}
}

// writeSidecar persists a job's failure budget to its .failed sidecar
// next to the FINAL output path — never the transient .processing copy,
// which never survives a successful encode (docs/adr/0002). After
// MarkFailed, job.Attempts already includes the failure being recorded;
// after MarkCancelled, it is the preserved budget of an operator Cancel
// (GLOSSARY) — the restart restore path handles both the same way.
func writeSidecar(job *queue.Job, finalOutputPath, lastError string) {
	if err := state.Save(state.SidecarPath(finalOutputPath), &state.FailureRecord{
		SourcePath: job.SourcePath,
		Attempts:   job.Attempts,
		LastError:  lastError,
		LastFailed: state.Now().Format(time.RFC3339),
	}); err != nil {
		log.Printf("warning: writing failure sidecar failed: file=%s err=%v", job.SourcePath, err)
	}
}

// runJob encodes a single dequeued job and applies its outcome to the
// queue. It returns when the job is finished (one way or another), so
// deferred cleanup runs per job rather than accumulating across the
// worker's loop iterations.
func runJob(id int, q *queue.Queue, enc *encode.Encoder, cfg *config.Config, paths *discovery.Paths, stop <-chan struct{}, job *queue.Job, tracker *inflight.Tracker, jrnl *journal.Journal) {
	log.Printf("encoding: worker=%d file=%s", id, job.SourcePath)

	// Final output path, derived through the shared Paths so the
	// worker, the planner, and the API can never disagree about it
	// (ADR 0010). The encoding writes to the .processing staging copy
	// first, then gets moved here on success.
	finalOutputPath := paths.Final(job.RelativePath)

	// The completion journal records the source as it stood at encode
	// start (ADR 0002: size+mtime at encode time); the skip oracle
	// compares every future discovery of this file against it.
	var srcSize int64
	var srcModTime time.Time
	if srcInfo, statErr := os.Stat(job.SourcePath); statErr == nil {
		srcSize, srcModTime = srcInfo.Size(), srcInfo.ModTime()
	} else {
		log.Printf("warning: could not fingerprint source at encode start: file=%s err=%v", job.SourcePath, statErr)
	}

	// Remove any partial file left in .processing by a previous killed
	// run (e.g. container restart mid-encode) so HandBrakeCLI never
	// writes alongside a stale partial that would later be published.
	if err := os.Remove(job.OutputPath); err != nil && !os.IsNotExist(err) {
		log.Printf("warning: failed to remove stale processing file %s: %v", job.OutputPath, err)
	}

	// Per-job context: NO artificial deadline — a real encode can run
	// for hours. It is cancelled only when the source file changes
	// mid-encode (via onChange, e.g. a Sonarr quality upgrade), which
	// signals the in-flight HandBrakeCLI process to stop.
	// (SHUTDOWN_GRACE is a SIGTERM courtesy window, not an encode
	// timeout; using it as one killed every encode longer than the
	// grace period and exhausted the retry budget.)
	jobCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Register this encode so a source-file change can signal it to stop
	// and the dashboard can show its live progress (ADR 0003). The entry
	// disappears with the job, whatever the outcome.
	tracker.Start(inflight.Entry{
		SourcePath:      job.SourcePath,
		OutputPath:      job.OutputPath,
		FinalOutputPath: finalOutputPath,
	}, cancel)
	defer tracker.Finish(job.SourcePath)

	// Encode duration for the dashboard metrics (ADR 0003): stamped
	// into the journal record at completion. Additive — entries that
	// predate it read zero, which the dashboard shows as unknown.
	startedAt := time.Now()

	result, err := enc.Encode(jobCtx, job.SourcePath, job.OutputPath, func(pct float64) {
		tracker.SetProgress(job.SourcePath, pct)
	})

	// The encode was signalled to stop mid-run. Which stop decides the
	// outcome (GLOSSARY): an operator Cancel parks the job with its
	// attempt budget preserved — durable via sidecar, re-armable by
	// command or source change — while a source-file change (e.g. a
	// Sonarr quality upgrade) is not a failure at all: drop the job and
	// let the poller re-enqueue fresh once the file re-stabilizes.
	if jobCtx.Err() != nil {
		if job.OutputPath != "" {
			if err := os.Remove(job.OutputPath); err != nil && !os.IsNotExist(err) {
				log.Printf("warning: failed to remove partial processing file: %v", err)
			}
		}
		if tracker.OperatorCancelled(job.SourcePath) {
			const reason = "cancelled by operator"
			q.MarkCancelled(job.SourcePath, reason)
			writeSidecar(job, finalOutputPath, reason)
			log.Printf("encode cancelled by operator; job parked with attempts preserved: worker=%d file=%s attempts=%d",
				id, job.SourcePath, job.Attempts)
			return
		}
		q.MarkDone(job.SourcePath)
		log.Printf("encode cancelled due to source file change; will re-process once stable: worker=%d file=%s", id, job.SourcePath)
		return
	}

	if err != nil {
		log.Printf("encode invocation error: worker=%d file=%s err=%v", id, job.SourcePath, err)
		q.MarkFailed(job.SourcePath, err.Error(), cfg.MaxAttempts)
		writeSidecar(job, finalOutputPath, err.Error())
		return
	}

	switch {
	case result.Success:
		q.MarkDone(job.SourcePath)
		// Clear the failure record next to the FINAL output path. This
		// used to point at the .processing staging copy, where no
		// sidecar was ever written — a silent no-op, and exactly the
		// staging-path drift ADR 0001 documented.
		if err := state.Remove(state.SidecarPath(finalOutputPath)); err != nil {
			log.Printf("warning: removing failure sidecar failed: file=%s err=%v", job.SourcePath, err)
		}
		// Move the encoded file from /output/.processing/... to its final
		// location at /output/... so consumers always see fully-encoded files.
		// Ensure the destination directory exists.
		// Use 0o775 to ensure group write permission, per the umask 002
		// contract inherited from the original hbbatch script.
		if err := os.MkdirAll(filepath.Dir(finalOutputPath), 0o775); err != nil {
			log.Printf("failed to create destination directory: %v", err)
		} else if err := os.Rename(job.OutputPath, finalOutputPath); err != nil {
			log.Printf("failed to move encoded file from processing to final location: %v", err)
		} else {
			log.Printf("moved encoded file to final location: %s -> %s", job.OutputPath, finalOutputPath)
		}
		// Journal the completion as witnessed, with the fingerprint
		// captured at encode start: an unchanged source skips on every
		// future discovery; a changed one (Sonarr upgrade) re-encodes.
		// This also upgrades any earlier inferred completion of the
		// same output to a witnessed one.
		if err := jrnl.Append(journal.Record{
			SourcePath:    job.SourcePath,
			OutputPath:    finalOutputPath,
			SourceSize:    srcSize,
			SourceModTime: srcModTime,
			Witnessed:     true,
			DurationMs:    time.Since(startedAt).Milliseconds(),
		}); err != nil {
			log.Printf("warning: journaling completion failed: file=%s err=%v", job.SourcePath, err)
		}
		log.Printf("encode complete: worker=%d file=%s output=%s", id, job.SourcePath, job.OutputPath)

	case result.Skip:
		q.MarkDone(job.SourcePath)
		// The encoder skipped the file (e.g. probe failure); remove the
		// partial processing file so it doesn't linger.
		if err := os.Remove(job.OutputPath); err != nil && !os.IsNotExist(err) {
			log.Printf("failed to remove partial processing file: %v", err)
		}
		log.Printf("skip: worker=%d file=%s reason=%s", id, job.SourcePath, result.Stderr)

	default:
		q.MarkFailed(job.SourcePath, result.Stderr, cfg.MaxAttempts)
		// Persist the failure budget next to the final output so a
		// restart restores attempts and parked status (ADR 0002). A
		// source-change cancel must NOT reach this branch — cancellations
		// are re-processed fresh, never counted as failures.
		writeSidecar(job, finalOutputPath, result.FormatError(job.SourcePath))
		// Remove the partial processing file so the job can be retried
		// without the old file interfering.
		if err := os.Remove(job.OutputPath); err != nil && !os.IsNotExist(err) {
			log.Printf("failed to remove partial processing file: %v", err)
		}
		lastProgress := ""
		if result.LastProgress != "" {
			lastProgress = fmt.Sprintf(" progress=%s", result.LastProgress)
		}
		log.Printf("encode failed: worker=%d file=%s attempt=%d max=%d%s err=%s",
			id, job.SourcePath, job.Attempts+1, cfg.MaxAttempts, lastProgress, result.FormatError(job.SourcePath))

		if !q.IsParked(job.SourcePath) {
			backoff := time.Duration(1<<(job.Attempts)) * time.Minute
			if backoff > 24*time.Hour {
				backoff = 24 * time.Hour
			}
			log.Printf("scheduling retry: worker=%d file=%s in=%v", id, job.SourcePath, backoff)
			// Wait out the backoff, but stop waiting if the watcher is
			// shutting down (a plain time.Sleep would block shutdown
			// for up to the full backoff).
			select {
			case <-time.After(backoff):
			case <-stop:
				return
			}
			q.Enqueue(job.SourcePath, job.OutputPath, job.RelativePath, false)
		} else {
			log.Printf("job parked after max attempts: worker=%d file=%s attempts=%d",
				id, job.SourcePath, job.Attempts)
		}
	}
}
