package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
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
	inputDir  = flag.String("input-dir", "", "watched source folder (overrides the config.json INPUT_DIR)")
	outputDir = flag.String("output-dir", "", "published output folder (overrides the config.json OUTPUT_DIR)")
	workDir   = flag.String("work-dir", "", "work root: state + staging home (overrides WORK_DIR; defaults to OUTPUT_DIR)")
	configDir = flag.String("config-dir", "", "config directory (overrides the hardcoded /config; escape for non-docker runs)")
	dryRun    = flag.Bool("dry-run", false, "show commands without encoding")
)

// buildVersion identifies the watcher build. Bump it alongside behavior
// changes: the startup log line shows it, so `docker compose logs` always
// reveals which code the container is actually running (the image is only
// refreshed on an explicit `docker compose build` / `up --build`).
const buildVersion = "2026-12-30-alpha-buckets"

func main() {
	flag.Parse()

	cfg, err := config.LoadFrom(*configDir)
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}
	if *inputDir != "" {
		cfg.InputDir = *inputDir
	}
	if *outputDir != "" {
		cfg.OutputDir = *outputDir
	}
	if *workDir != "" {
		cfg.WorkDir = *workDir
	} else if *outputDir != "" {
		// An unset work root follows the output tree (ADR 0011) —
		// including wherever the -output-dir flag just moved it,
		// or the Load-time default would name a stale path and arm
		// relocation by accident.
		cfg.WorkDir = cfg.OutputDir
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

	// A phantom input directory is a broken deployment, not a
	// degraded one (ADR 0014, the v1.3.0 soak's second lesson: the
	// watcher ran a whole session "healthy" against a directory
	// that did not exist). Refuse like the preset gate — the
	// container restart-loops visibly with the reason in docker
	// logs, instead of sitting inert while reporting a good start.
	if err := validateInputDir(cfg.InputDir); err != nil {
		log.Fatalf("input directory does not exist: %s — mount your media at the input path (or set INPUT_DIR in %s/config.json) and restart: %v",
			cfg.InputDir, cfg.ConfigDir, err)
	}

	// The output mapping (ADR 0010): ordered regex rules from
	// config.json rewriting input-relative paths into the output
	// tree's structure. A rule that won't compile is a broken
	// deployment, not a per-file failure — every encode would carry a
	// path the operator never meant — so refuse to start, naming the
	// rule (the preset-gate precedent, ADR 0008).
	mapping, err := discovery.NewOutputMapping(cfg.OutputMappings, cfg.AlphaIgnorePrefixes)
	if err != nil {
		log.Fatalf("OUTPUT_MAPPINGS is not usable: %v — fix /config/config.json and restart", err)
	}

	log.Printf("starting handbrake-batch watcher: build=%s input=%s output=%s preset=%s max_jobs=%d stability_sec=%d max_attempts=%d api_port=%d",
		buildVersion, cfg.InputDir, cfg.OutputDir, presetFile, cfg.MaxJobs, cfg.StabilitySec, cfg.MaxAttempts, cfg.APIPort)

	// ADR 0013's deprecation surface: every moved knob still set in
	// the environment works this release — env stays authoritative —
	// but each is named here so the migration to config.json is a
	// logged fact rather than a surprise at v2.0, where these keys
	// stop being read entirely (and log as ignored).
	for _, key := range cfg.DeprecatedEnv {
		log.Printf("deprecation: %s is set in the environment; it still works in this release but its home is /config/config.json (env support is removed in v2.0)", key)
	}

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

	// The work root (ADR 0011): everything that is not an output —
	// staging, sidecars, journal, heartbeat, census marker — lives
	// here, mirroring the output tree's structure. Defaults to the
	// output tree; a separate WORK_DIR relocates it, and the startup
	// that first sees one migrates the legacy state files into it
	// (adoptWorkRoot below) before anything opens them.
	workDir := cfg.WorkDir
	relocated := workDir != "" && workDir != cfg.OutputDir
	if relocated {
		adoptWorkRoot(cfg.OutputDir, workDir)
	}

	// The completion journal is the skip oracle's store (ADR 0002): an
	// append-only JSONL at <work>/.history.jsonl recording each source's
	// size+mtime at encode time. A watcher that cannot read it would
	// silently re-encode the whole library on every restart — the exact
	// drift this workstream exists to kill — so fail loudly instead.
	jrnl, err := journal.Open(filepath.Join(workDir, ".history.jsonl"), cfg.HistoryMaxEntries)
	if err != nil {
		log.Fatalf("failed to open completion journal: %v", err)
	}

	// Paths used during encoding.
	// HandBrakeCLI writes to <work>/.processing/<mirrored-path> so that the
	// final /output/<mirrored-path> is only populated after a successful
	// encode.
	processingDir := filepath.Join(workDir, ".processing")

	// Ensure the processing directory exists (create it if absent).
	// Use 0o775 to ensure group write permission, per the umask 002 contract
	// inherited from the original hbbatch script.
	if err := os.MkdirAll(processingDir, 0o775); err != nil {
		log.Printf("warning: failed to create processing dir %s: %v", processingDir, err)
	}

	// Paths owns every input/output derivation (ADR 0010) and the
	// work-root re-rooting (ADR 0011): the planner, the census, the
	// API command handlers, and the worker all hold this one
	// instance, so where a file lands and where its state lives can
	// never be derived two ways. The config attaches before anything
	// reads a path — both are process-lifetime.
	paths := discovery.NewPaths(cfg.InputDir, cfg.OutputDir, processingDir)
	paths.SetMapping(mapping)
	if relocated {
		paths.SetWorkRoot(workDir)
	}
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
	// ADR 0016: the journal vouches completion even when the encoded
	// file has moved on — config.json's JOURNAL_VOUCH, defaulting on.
	// The planner's zero value is the pre-v2 rule so tests written
	// against it stay pinned; the watcher bridges the default here.
	planner.SetJournalVouch(cfg.JournalVouch)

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

	heartbeatPath := filepath.Join(workDir, ".heartbeat")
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
	// poller owns the window, so it owns the countdown. Debug logging
	// comes from config (ADR 0013): the poller no longer reads the
	// environment itself.
	p := poller.New(cfg.InputDir, cfg.StabilitySec, cfg.DebugLogging, onChange, touchHeartbeat)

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
	if cfg.SkipExistingOnStart && discovery.StartupCensusDue(workDir) {
		log.Printf("startup census active (SKIP_EXISTING_ON_START): files present in the input tree at this moment will be recorded as skipped at startup (ADR 0009)")
		startupSink = planner.OnStartupCensus
		startupDone = func() {
			if err := discovery.MarkStartupCensusDone(workDir); err != nil {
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

// adoptWorkRoot migrates a deployment's legacy state into a newly
// configured work root (ADR 0011), at the startup that first sees one.
// Held flags and failure budgets live in the legacy sidecars, so they
// must move or restarts would silently drop operator commands; the
// journal must move or the skip oracle would open empty and re-encode
// the whole library. Everything is copied by content and the legacy
// file removed afterwards — deliberately not a rename, because the
// work root may be its own mount and rename(2) does not cross
// filesystems. Idempotent by construction: a second startup finds
// nothing left at the legacy locations. Failures log and leave the
// legacy file in place: a state file left behind is recoverable, a
// half-moved one is not.
func adoptWorkRoot(outputDir, workDir string) {
	if err := os.MkdirAll(workDir, 0o775); err != nil {
		log.Printf("warning: cannot create work root %s: %v — legacy state stays in the output tree", workDir, err)
		return
	}
	sidecars := adoptLegacySidecars(outputDir, workDir)
	files := adoptLegacyFiles(outputDir, workDir, ".history.jsonl", ".startup-skip.done")
	partials := adoptLegacyDir(outputDir, workDir, ".processing")
	// The heartbeat is transient: the poller writes a fresh one at
	// the work root on its first tick, so the legacy file is not
	// moved but removed — a stale timestamp in the output tree is
	// exactly the litter the work root exists to end.
	heartbeats := 0
	if err := os.Remove(filepath.Join(outputDir, ".heartbeat")); err == nil {
		heartbeats = 1
	}
	log.Printf("work root adopted (ADR 0011): moved %d sidecar(s), %d state file(s), %d staging partial(s), removed %d stale heartbeat(s) from the output tree to %s",
		sidecars, files, partials, heartbeats, workDir)
}

// skipWorkRoot reports whether a walked path is the work root's own
// subtree — legal inside the output tree, but the migration must
// never re-root the work tree onto itself.
func skipWorkRoot(workDir, path string, d os.DirEntry) error {
	if under(workDir, path) {
		if d != nil && d.IsDir() {
			return filepath.SkipDir
		}
		return filepath.SkipAll
	}
	return nil
}

// under reports whether path lies inside dir (never equal to it).
func under(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != "." && !strings.HasPrefix(rel, "..")
}

// adoptLegacySidecars walks the output tree for legacy .failed
// sidecars and re-roots each into the work tree through state's own
// Load/Save (Save creates the mirrored parent directories — the
// nested-sidecar soak lesson), removing the legacy file afterwards.
func adoptLegacySidecars(outputDir, workDir string) int {
	moved := 0
	_ = filepath.WalkDir(outputDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable subtree: leave it; next startup retries
		}
		if err := skipWorkRoot(workDir, path, d); err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".failed") {
			return nil
		}
		rec, err := state.Load(path)
		if err != nil {
			log.Printf("warning: skipping unreadable legacy sidecar %s: %v", path, err)
			return nil
		}
		if err := state.Save(filepath.Join(workDir, relUnder(outputDir, path)), rec); err != nil {
			log.Printf("warning: moving legacy sidecar %s failed: %v", path, err)
			return nil
		}
		if err := os.Remove(path); err != nil {
			log.Printf("warning: legacy sidecar moved but the original %s remains: %v", path, err)
			return nil
		}
		moved++
		return nil
	})
	return moved
}

// adoptLegacyFiles moves the output root's flat state files (the
// journal, the census marker) when the work-side file does not exist
// — a present work-side file is authoritative (the deployment
// already ran under relocation).
func adoptLegacyFiles(outputDir, workDir string, names ...string) int {
	moved := 0
	for _, name := range names {
		legacy := filepath.Join(outputDir, name)
		adopted := filepath.Join(workDir, name)
		if _, err := os.Stat(adopted); err == nil {
			continue
		}
		data, err := os.ReadFile(legacy)
		if err != nil {
			continue // absent or unreadable: nothing to adopt
		}
		if err := os.WriteFile(adopted, data, 0o644); err != nil {
			log.Printf("warning: moving %s into the work root failed: %v", name, err)
			continue
		}
		if err := os.Remove(legacy); err != nil {
			log.Printf("warning: %s copied to the work root but the original remains: %v", name, err)
			continue
		}
		moved++
	}
	return moved
}

// adoptLegacyDir moves a legacy staging subtree (the .processing
// partials) into the work root, keeping its shape, then removes the
// drained legacy tree — directories bottom-up, children first
// (WalkDir visits parents before children, so the collected order
// reversed is the removal order). Partials are dead weight — each
// job removes its own before encoding — but they do not belong in
// the output tree either, and neither does the empty skeleton the
// drained tree would otherwise leave behind (the soak's finding:
// a single os.Remove on the top dir fails ENOTEMPTY whenever real
// libraries' nested partials made subdirectories). os.Remove per
// directory keeps the leave-on-failure contract: anything unreadable
// left inside refuses, keeps its parents, and the warning names it
// for the next startup's retry.
func adoptLegacyDir(outputDir, workDir, name string) int {
	legacy := filepath.Join(outputDir, name)
	adopted := filepath.Join(workDir, name)
	if legacy == adopted {
		return 0
	}
	moved := 0
	var dirs []string
	_ = filepath.WalkDir(legacy, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // no legacy tree, or an unreadable subtree: leave it
		}
		if err := skipWorkRoot(workDir, path, d); err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, path)
			return os.MkdirAll(filepath.Join(adopted, relUnder(legacy, path)), 0o775)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(adopted, relUnder(legacy, path))), 0o775); err != nil {
			return nil
		}
		if err := os.WriteFile(filepath.Join(adopted, relUnder(legacy, path)), data, 0o644); err != nil {
			return nil
		}
		if err := os.Remove(path); err == nil {
			moved++
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i]) // refuses safely on a dir with leftovers
	}
	if _, err := os.Stat(legacy); err == nil {
		log.Printf("warning: legacy staging dir %s could not be fully removed — something inside did not move; the next startup retries", legacy)
	}
	return moved
}

// relUnder renders path as a dir-relative slash path, or the base
// name when it is not under dir.
func relUnder(dir, path string) string {
	if rel, err := filepath.Rel(dir, path); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return filepath.Base(path)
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

// validateInputDir reports whether the watcher's input directory
// exists (ADR 0014). The refusal gate exists because the poller
// otherwise starts "successfully" against a phantom path and sits
// inert forever — the v1.3.0 soak's invisible zombie.
func validateInputDir(inputDir string) error {
	info, err := os.Stat(inputDir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s exists but is not a directory", inputDir)
	}
	return nil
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
// at the FINAL output path's sidecar location — under the work root
// when one is configured, next to the output otherwise (ADR 0011) —
// never the transient .processing copy, which never survives a
// successful encode (docs/adr/0002). After
// MarkFailed, job.Attempts already includes the failure being recorded;
// after MarkCancelled, it is the preserved budget of an operator Cancel
// (GLOSSARY) — the restart restore path handles both the same way.
func writeSidecar(job *queue.Job, paths *discovery.Paths, finalOutputPath, lastError string) {
	if err := state.Save(paths.Sidecar(finalOutputPath), &state.FailureRecord{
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
	}, job.Override)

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
			writeSidecar(job, paths, finalOutputPath, reason)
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
		writeSidecar(job, paths, finalOutputPath, err.Error())
		return
	}

	switch {
	case result.Success:
		// Publish atomically as consumers can observe (issue #58):
		// rename when staging and final share a filesystem; when the
		// work root is its own mount, copy by content to the
		// destination's filesystem and rename within it — the same
		// principle the ADR 0011 migration already applies to state,
		// applied at last to the path that moves the actual media.
		if err := publish(job.OutputPath, finalOutputPath); err != nil {
			// A publish failure is an encode failure in every way
			// that matters: the file did not land, so nothing may
			// vouch it. The first cut of the work root logged the
			// rename failure and journaled the completion anyway —
			// the journal vouched outputs that never existed, the
			// skip oracle stayed blind to them, and every restart
			// re-encoded the batch.
			reason := fmt.Sprintf("publish failed: %v", err)
			log.Printf("encode succeeded but publishing failed; treated as a failure: worker=%d file=%s err=%v", id, job.SourcePath, err)
			q.MarkFailed(job.SourcePath, reason, cfg.MaxAttempts)
			failJob(id, q, paths, stop, job, finalOutputPath, reason)
			return
		}
		log.Printf("moved encoded file to final location: %s -> %s", job.OutputPath, finalOutputPath)
		q.MarkDone(job.SourcePath)
		// Clear the failure record at its sidecar location (the work
		// root, or next to the FINAL output when none is configured —
		// ADR 0011). This used to point at the .processing staging
		// copy, where no sidecar was ever written — a silent no-op,
		// and exactly the staging-path drift ADR 0001 documented.
		if err := state.Remove(paths.Sidecar(finalOutputPath)); err != nil {
			log.Printf("warning: removing failure sidecar failed: file=%s err=%v", job.SourcePath, err)
		}
		// Journal the completion as witnessed, with the fingerprint
		// captured at encode start: an unchanged source skips on every
		// future discovery; a changed one (Sonarr upgrade) re-encodes.
		// This also upgrades any earlier inferred completion of the
		// same output to a witnessed one. The encode's business logic
		// rides along (ADR 0017): the Selection's per-track reasons
		// and the exact invocation the encode ran with.
		completion := journal.Record{
			SourcePath:    job.SourcePath,
			OutputPath:    finalOutputPath,
			SourceSize:     srcSize,
			SourceModTime: srcModTime,
			Witnessed:     true,
			DurationMs:    time.Since(startedAt).Milliseconds(),
			CLIArgs:       result.Args,
		}
		if result.Decision != nil {
			completion.Selection = &journal.SelectionRecord{
				AudioTrack:    result.Decision.Audio.Track,
				AudioLang:     result.Decision.Audio.Language,
				AudioReason:   result.Decision.Audio.Reason,
				AudioDetail:   result.Decision.Audio.Detail,
				SubtitleMode:  result.Decision.Subtitle.Mode,
				SubtitleTrack: result.Decision.Subtitle.Track,
				SubtitleLang:  result.Decision.Subtitle.Language,
				SubtitleTitle: result.Decision.Subtitle.Title,
				EnglishAudio:  result.Decision.EnglishAudio,
			}
		}
		if err := jrnl.Append(completion); err != nil {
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
		lastProgress := ""
		if result.LastProgress != "" {
			lastProgress = fmt.Sprintf(" progress=%s", result.LastProgress)
		}
		log.Printf("encode failed: worker=%d file=%s attempt=%d max=%d%s err=%s",
			id, job.SourcePath, job.Attempts+1, cfg.MaxAttempts, lastProgress, result.FormatError(job.SourcePath))
		failJob(id, q, paths, stop, job, finalOutputPath, result.FormatError(job.SourcePath))
	}
}

// failJob applies an encode failure's outcome, shared by every
// failure class (issue #58 adds a new one: a successful encode whose
// publish failed): the sidecar records the reason and budget for the
// restart restore (ADR 0002), the partial goes the way of every
// failed partial — removed, because the retry encodes fresh and the
// stale-partial cleanup at encode start is the next attempt's first
// act — and the backoff-or-park scheduling runs, interruptible by
// shutdown (a plain sleep would hold the process for up to 24h).
// Called AFTER MarkFailed: job.Attempts is already the post-failure
// budget, which is what the backoff math and the park check read.
func failJob(id int, q *queue.Queue, paths *discovery.Paths, stop <-chan struct{}, job *queue.Job, finalOutputPath, reason string) {
	writeSidecar(job, paths, finalOutputPath, reason)
	if err := os.Remove(job.OutputPath); err != nil && !os.IsNotExist(err) {
		log.Printf("failed to remove partial processing file: %v", err)
	}
	if !q.IsParked(job.SourcePath) {
		backoff := time.Duration(1<<(job.Attempts)) * time.Minute
		if backoff > 24*time.Hour {
			backoff = 24 * time.Hour
		}
		log.Printf("scheduling retry: worker=%d file=%s in=%v", id, job.SourcePath, backoff)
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

// publish lands a finished encode at its final output path,
// atomically as consumers can observe (issue #58): a same-filesystem
// rename when staging and final share a device — and, when the work
// root is its own mount, a copy by content to a temporary ON THE
// DESTINATION filesystem followed by a rename within it, which is
// atomic because it never crosses a device. rename(2) returns EXDEV
// across mounts; the ADR 0011 migration already knew this and
// copies state for exactly that reason — the publish path kept its
// same-filesystem rename, so every separate-mount work root
// stranded its finished encodes in .processing (the operator's
// production report: hours of encode per file, re-burned at every
// restart, because the journal was still vouching outputs that
// never landed).
func publish(staging, final string) error {
	if err := os.MkdirAll(filepath.Dir(final), 0o775); err != nil {
		return err
	}
	if err := os.Rename(staging, final); !isCrossDevice(err) {
		return err
	}
	return publishCrossDevice(staging, final)
}

// publishCrossDevice moves staging to final across a filesystem
// boundary: copy by content beside the final path, then rename
// within the destination filesystem — the completion rename never
// crosses a device, so consumers still never see a partial file
// (the atomic-publish contract, ADR 0001's glossary).
func publishCrossDevice(staging, final string) error {
	tmp := final + ".publishing"
	if err := copyFile(staging, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Remove(staging)
}

// copyFile copies src to dst with src's mode — the umask-002
// group-write contract rides on the source's permissions, and the
// copy restores them explicitly: creation modes are umask-masked,
// and a caller whose umask differs from the watcher's own 002
// would otherwise land the output with the wrong group bits.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, info.Mode())
}

// isCrossDevice reports whether err is rename(2)'s EXDEV — the move
// crossed a filesystem boundary. Every other error (including nil)
// is not: publish returns it unchanged, because a same-device
// rename failure means something else is wrong and the fallback
// would only mask it.
func isCrossDevice(err error) bool {
	var linkErr *os.LinkError
	return errors.As(err, &linkErr) && errors.Is(err, syscall.EXDEV)
}
