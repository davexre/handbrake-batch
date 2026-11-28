package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"handbrake-batch/watcher/internal/config"
	"handbrake-batch/watcher/internal/encode"
	"handbrake-batch/watcher/internal/poller"
	"handbrake-batch/watcher/internal/queue"
	"handbrake-batch/watcher/internal/state"
)

var (
	inputDir  = flag.String("input-dir", "", "watched source folder (overrides INPUT_DIR)")
	outputDir = flag.String("output-dir", "", "published output folder (overrides OUTPUT_DIR)")
	dryRun    = flag.Bool("dry-run", false, "show commands without encoding")
)

// encodeInFlight tracks an encode currently running in a worker so that a
// source-file change (e.g. a Sonarr quality upgrade replacing the file while
// it is being transcoded) can signal it to stop.
type encodeInFlight struct {
	cancel           context.CancelFunc
	outputPath       string // path where hbbatch is writing (under /output/.processing/)
	finalOutputPath  string // final destination under /output/ (after successful move)
	output           string // alias for outputPath for backward compatibility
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

	log.Printf("starting handbrake-batch watcher: input=%s output=%s preset=%s max_jobs=%d stability_sec=%d max_attempts=%d",
		cfg.InputDir, cfg.OutputDir, cfg.PresetFile, cfg.MaxJobs, cfg.StabilitySec, cfg.MaxAttempts)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	q := queue.NewQueue()
	enc := encode.NewEncoder(cfg.HBBatch, encode.EnvFor(
		cfg.InputDir, cfg.OutputDir, cfg.PresetFile, cfg.PresetName,
		cfg.HandBrake, cfg.FFProbe, cfg.DryRun,
	), cfg.DryRun)

	// inFlight tracks encodes currently running so that a source-file change
	// (e.g. a Sonarr quality upgrade replacing the file mid-encode) can
	// signal the in-flight HandBrake process to stop before re-processing.
	inFlight := make(map[string]*encodeInFlight)
	var inFlightMu sync.Mutex

	// onChange fires when an enqueued file changes on disk. If that file is
	// currently being encoded, signal the encode to stop; the worker then
	// cleans up partial output and the poller re-enqueues the file once it
	// re-stabilizes (fresh job, attempts reset).
	onChange := func(path string) {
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
		go worker(i, q, enc, cfg, workerStop, &wg, inFlight, &inFlightMu)
	}

	// Paths used during encoding.
	// hbbatch writes to /output/.processing/<mirrored-path> so that the final
	// /output/<mirrored-path> is only populated after a successful encode.
	processingDir := filepath.Join(cfg.OutputDir, ".processing")
	
	// Ensure the processing directory exists (create it if absent).
	if err := os.MkdirAll(processingDir, 0o755); err != nil {
		log.Printf("warning: failed to create processing dir %s: %v", processingDir, err)
	} else if cfg.PUID > 0 && cfg.PGID > 0 {
		if err := os.Chown(processingDir, cfg.PUID, cfg.PGID); err != nil {
			log.Printf("warning: failed to chown processing dir %s: %v", processingDir, err)
		}
	}
	heartbeatPath := filepath.Join(cfg.OutputDir, ".heartbeat")
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				os.WriteFile(heartbeatPath, []byte(time.Now().Format(time.RFC3339)), 0o644)
			if cfg.PUID > 0 && cfg.PGID > 0 {
				if err := os.Chown(heartbeatPath, cfg.PUID, cfg.PGID); err != nil {
					log.Printf("warning: failed to chown heartbeat: %v", err)
				}
			}
			}
		}
	}()

	// Run the poller. It calls onCandidate for each stable file, which
	// enqueues a job into the shared queue for the worker pool.
	p := poller.New(cfg.InputDir, cfg.StabilitySec, onChange)
	pollerDone := make(chan error, 1)
	go func() {
		pollerDone <- p.Run(ctx, func(path string) {
			rel, err := filepath.Rel(cfg.InputDir, path)
			if err != nil {
				rel = path
			}
			// Output lands under /output/.processing/... during encoding,
			// then gets atomically moved to its final /output/<path> location
			// after a successful encode.
			processingPath := filepath.Join(processingDir, strings.TrimSuffix(rel, filepath.Ext(rel))+".m4v")
			q.Enqueue(path, processingPath, rel, false)
		}, cfg.PollInterval)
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
func worker(id int, q *queue.Queue, enc *encode.Encoder, cfg *config.Config, stop <-chan struct{}, wg *sync.WaitGroup, inFlight map[string]*encodeInFlight, inFlightMu *sync.Mutex) {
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

		log.Printf("encoding: worker=%d file=%s", id, job.SourcePath)

		// Run encode with a per-job context so a single stuck file doesn't
		// block the worker forever during graceful shutdown.
		jobCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownGrace)

		// Final output path (under /output/<mirrored-path>), derived from the
		// job's relative path. The encoding writes to /output/.processing/...
		// first, then gets moved here on success.
		finalOutputPath := filepath.Join(cfg.OutputDir, strings.TrimSuffix(job.RelativePath, filepath.Ext(job.RelativePath))+".m4v")

		// Register this encode so a source-file change can signal it to stop.
		// outputPath is where hbbatch writes (under /output/.processing/),
		// finalOutputPath is the destination /output/<mirrored-path> after a successful encode.
		inFlightMu.Lock()
		inFlight[job.SourcePath] = &encodeInFlight{
			cancel:         cancel,
			outputPath:     job.OutputPath,
			finalOutputPath: finalOutputPath,
		}
		inFlightMu.Unlock()
		defer func() {
			inFlightMu.Lock()
			delete(inFlight, job.SourcePath)
			inFlightMu.Unlock()
			cancel()
		}()

		result, err := enc.Encode(jobCtx, job.SourcePath, job.OutputPath)

		// If the context was cancelled, the source file changed mid-encode
		// (e.g. a Sonarr quality upgrade). HandBrake/hbbatch was signalled to
		// stop. Remove any partial output from the processing directory so the
		// re-enqueued job won't skip it, then return to the loop — the poller
		// re-enqueues the file once it re-stabilizes (fresh job, attempts reset).
		if jobCtx.Err() == context.Canceled {
			if job.OutputPath != "" {
				os.Remove(job.OutputPath) // removes /output/.processing/...
			}
			// Also remove any partial final output if it exists from a prior run
			if inf, ok := inFlight[job.SourcePath]; ok && inf.finalOutputPath != "" {
				os.Remove(inf.finalOutputPath)
			}
			log.Printf("encode cancelled due to source file change; will re-process once stable: worker=%d file=%s", id, job.SourcePath)
			continue
		}

		if err != nil {
			log.Printf("encode invocation error: worker=%d file=%s err=%v", id, job.SourcePath, err)
			q.MarkFailed(job.SourcePath, err.Error(), cfg.MaxAttempts)
			continue
		}

		switch {
		case result.Success:
			q.MarkDone(job.SourcePath)
			state.Remove(state.SidecarPath(job.OutputPath))
			// Move the encoded file from /output/.processing/... to its final
			// location at /output/... so consumers always see fully-encoded files.
			if finalInf, ok := inFlight[job.SourcePath]; ok && finalInf.finalOutputPath != "" {
				// Ensure the destination directory exists
				if err := os.MkdirAll(filepath.Dir(finalInf.finalOutputPath), 0o755); err != nil {
					log.Printf("failed to create destination directory: %v", err)
				} else if err := os.Rename(job.OutputPath, finalInf.finalOutputPath); err != nil {
					log.Printf("failed to move encoded file from processing to final location: %v", err)
				} else {
					log.Printf("moved encoded file to final location: %s -> %s", job.OutputPath, finalInf.finalOutputPath)
					if cfg.PUID > 0 && cfg.PGID > 0 {
						if err := os.Chown(finalInf.finalOutputPath, cfg.PUID, cfg.PGID); err != nil {
							log.Printf("warning: failed to chown final output %s: %v", finalInf.finalOutputPath, err)
						}
					}
				}
			} else {
				log.Printf("no in-flight info to determine final output path for: %s", job.SourcePath)
			}
			log.Printf("encode complete: worker=%d file=%s output=%s", id, job.SourcePath, job.OutputPath)

		case result.Skip:
			q.MarkDone(job.SourcePath)
			// Output already exists at final location; remove the partial
			// processing file so it doesn't linger.
			if err := os.Remove(job.OutputPath); err != nil && !os.IsNotExist(err) {
				log.Printf("failed to remove partial processing file: %v", err)
			}
			log.Printf("skip (output exists): worker=%d file=%s", id, job.SourcePath)

		default:
			q.MarkFailed(job.SourcePath, result.Stderr, cfg.MaxAttempts)
			// Remove the partial processing file so the job can be retried
			// without the old file interfering.
			if err := os.Remove(job.OutputPath); err != nil && !os.IsNotExist(err) {
				log.Printf("failed to remove partial processing file: %v", err)
			}
			log.Printf("encode failed: worker=%d file=%s attempt=%d max=%d err=%s",
				id, job.SourcePath, job.Attempts+1, cfg.MaxAttempts, result.FormatError(job.SourcePath))

			if !q.IsParked(job.SourcePath) {
				backoff := time.Duration(1<<(job.Attempts)) * time.Minute
				if backoff > 24*time.Hour {
					backoff = 24 * time.Hour
				}
				log.Printf("scheduling retry: worker=%d file=%s in=%v", id, job.SourcePath, backoff)
				time.Sleep(backoff)
				q.Enqueue(job.SourcePath, job.OutputPath, job.RelativePath, false)
			} else {
				log.Printf("job parked after max attempts: worker=%d file=%s attempts=%d",
					id, job.SourcePath, job.Attempts)
			}
		}
	}
}
