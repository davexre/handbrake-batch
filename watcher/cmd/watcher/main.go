package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"handbrake-batch/watcher/internal/config"
	"handbrake-batch/watcher/internal/discovery"
	"handbrake-batch/watcher/internal/encode"
	"handbrake-batch/watcher/internal/journal"
	"handbrake-batch/watcher/internal/poller"
	"handbrake-batch/watcher/internal/queue"
	"handbrake-batch/watcher/internal/state"
)

var (
	inputDir  = flag.String("input-dir", "", "watched source folder (overrides INPUT_DIR)")
	outputDir = flag.String("output-dir", "", "published output folder (overrides OUTPUT_DIR)")
	dryRun    = flag.Bool("dry-run", false, "show commands without encoding")
)

// buildVersion identifies the watcher build. Bump it alongside behavior
// changes: the startup log line shows it, so `docker compose logs` always
// reveals which code the container is actually running (the image is only
// refreshed on an explicit `docker compose build` / `up --build`).
const buildVersion = "2026-12-01-durable-state"

// encodeInFlight tracks an encode currently running in a worker so that a
// source-file change (e.g. a Sonarr quality upgrade replacing the file while
// it is being transcoded) can signal it to stop. progress is the latest live
// percentage reported by HandBrakeCLI's stream.
type encodeInFlight struct {
	cancel          context.CancelFunc
	outputPath      string // path where HandBrakeCLI is writing (under /output/.processing/)
	finalOutputPath string // final destination under /output/ (after successful move)
	progress        float64
}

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

	log.Printf("starting handbrake-batch watcher: build=%s input=%s output=%s preset=%s max_jobs=%d stability_sec=%d max_attempts=%d",
		buildVersion, cfg.InputDir, cfg.OutputDir, cfg.PresetFile, cfg.MaxJobs, cfg.StabilitySec, cfg.MaxAttempts)

	// hbbatch set umask 002 so created files stayed group-writable, matching
	// the 0o775 directory permissions used throughout. The watcher inherits
	// that contract now that the transcoder runs in-process.
	syscall.Umask(0o002)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	q := queue.NewQueue()
	enc := encode.NewEncoder(
		cfg.HandBrake, cfg.FFProbe, cfg.PresetFile, cfg.PresetName, cfg.DryRun,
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

	// The planner owns the durable-state decision tree for each stable
	// file (ADR 0002): skip via the journal oracle, inferred completion
	// for pre-journal outputs, sidecar restore with the attempt budget,
	// or re-arm on source change. It is the single seam between the
	// poller and the queue — neither knows about the other's state.
	planner := discovery.New(cfg.InputDir, cfg.OutputDir, processingDir, cfg.MaxAttempts, jrnl, q)

	// inFlight tracks encodes currently running so that a source-file change
	// (e.g. a Sonarr quality upgrade replacing the file mid-encode) can
	// signal the in-flight HandBrake process to stop before re-processing.
	inFlight := make(map[string]*encodeInFlight)
	var inFlightMu sync.Mutex

	// onChange fires when an enqueued file changes on disk. The change
	// re-arms the job — fresh encode, fresh attempt budget, sidecar
	// cleared — once the file re-stabilizes. If the file is currently
	// being encoded, also signal the encode to stop; the worker then
	// cleans up partial output and the poller re-enqueues the file once
	// it re-stabilizes.
	onChange := func(path string) {
		planner.OnChange(path)

		inFlightMu.Lock()
		inf, ok := inFlight[path]
		if ok {
			delete(inFlight, path)
		}
		inFlightMu.Unlock()
		if !ok {
			return // not currently being encoded
		}
		log.Printf("source file changed mid-encode, signalling stop: %s", path)
		inf.cancel()
	}

	var wg sync.WaitGroup
	workerStop := make(chan struct{})

	// Start worker pool.
	for i := 0; i < cfg.MaxJobs; i++ {
		wg.Add(1)
		go worker(i, q, enc, cfg, workerStop, &wg, inFlight, &inFlightMu, jrnl)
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
	// into the shared queue for the worker pool).
	p := poller.New(cfg.InputDir, cfg.StabilitySec, onChange, touchHeartbeat)
	pollerDone := make(chan error, 1)
	go func() {
		pollerDone <- p.Run(ctx, planner.OnStable, cfg.PollInterval)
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

	if err := <-pollerDone; err != nil && err != context.Canceled {
		log.Printf("poller exited with error: %v", err)
	}
	log.Printf("watcher stopped")
}

// worker dequeues jobs and encodes them in a loop until stop is closed.
func worker(id int, q *queue.Queue, enc *encode.Encoder, cfg *config.Config, stop <-chan struct{}, wg *sync.WaitGroup, inFlight map[string]*encodeInFlight, inFlightMu *sync.Mutex, jrnl *journal.Journal) {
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

		runJob(id, q, enc, cfg, stop, job, inFlight, inFlightMu, jrnl)
	}
}

// writeSidecar persists a job's failure budget to its .failed sidecar
// next to the FINAL output path — never the transient .processing copy,
// which never survives a successful encode (docs/adr/0002). Callers run
// it after MarkFailed, so job.Attempts already includes the failure
// being recorded.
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
func runJob(id int, q *queue.Queue, enc *encode.Encoder, cfg *config.Config, stop <-chan struct{}, job *queue.Job, inFlight map[string]*encodeInFlight, inFlightMu *sync.Mutex, jrnl *journal.Journal) {
	log.Printf("encoding: worker=%d file=%s", id, job.SourcePath)

	// Final output path (under /output/<mirrored-path>), derived from the
	// job's relative path. The encoding writes to /output/.processing/...
	// first, then gets moved here on success.
	finalOutputPath := filepath.Join(cfg.OutputDir, discovery.OutputName(job.RelativePath))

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

	// Register this encode so a source-file change can signal it to stop.
	inFlightMu.Lock()
	inFlight[job.SourcePath] = &encodeInFlight{
		cancel:          cancel,
		outputPath:      job.OutputPath,
		finalOutputPath: finalOutputPath,
	}
	inFlightMu.Unlock()
	defer func() {
		inFlightMu.Lock()
		delete(inFlight, job.SourcePath)
		inFlightMu.Unlock()
	}()

	result, err := enc.Encode(jobCtx, job.SourcePath, job.OutputPath, func(pct float64) {
		// Record live progress on the in-flight entry so a future
		// dashboard can show it; the entry disappears with the job.
		inFlightMu.Lock()
		if inf, ok := inFlight[job.SourcePath]; ok {
			inf.progress = pct
		}
		inFlightMu.Unlock()
	})

	// If the context was cancelled the source file changed mid-encode
	// (e.g. a Sonarr quality upgrade). HandBrakeCLI was signalled to
	// stop. Remove any partial output from the processing directory
	// and drop the job from the queue; the poller re-enqueues the file
	// once it re-stabilizes (fresh job, attempts reset).
	if jobCtx.Err() != nil {
		if job.OutputPath != "" {
			if err := os.Remove(job.OutputPath); err != nil && !os.IsNotExist(err) {
				log.Printf("warning: failed to remove partial processing file: %v", err)
			}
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
