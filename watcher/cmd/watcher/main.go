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
	cancel context.CancelFunc
	output string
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
	enc := encode.NewEncoder(cfg.HandBrake, encode.EnvFor(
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

	// Heartbeat: touch /output/.heartbeat every 5s for the container healthcheck.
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
			outPath := filepath.Join(cfg.OutputDir, strings.TrimSuffix(rel, filepath.Ext(rel))+".m4v")
			q.Enqueue(path, outPath, rel, false)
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

		// Register this encode so a source-file change can signal it to stop.
		inFlightMu.Lock()
		inFlight[job.SourcePath] = &encodeInFlight{cancel: cancel, output: job.OutputPath}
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
		// stop. Remove any partial output so the re-enqueued job won't skip
		// it, then return to the loop — the poller re-enqueues the file once
		// it re-stabilizes (fresh job, attempts reset).
		if jobCtx.Err() == context.Canceled {
			if job.OutputPath != "" {
				os.Remove(job.OutputPath)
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
			log.Printf("encode complete: worker=%d file=%s output=%s", id, job.SourcePath, job.OutputPath)

		case result.Skip:
			q.MarkDone(job.SourcePath)
			log.Printf("skip (output exists): worker=%d file=%s", id, job.SourcePath)

		default:
			q.MarkFailed(job.SourcePath, result.Stderr, cfg.MaxAttempts)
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
