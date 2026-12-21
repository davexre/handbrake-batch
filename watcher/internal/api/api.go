// Package api serves the operator surface decided in ADR 0003: the
// queue dashboard (one embedded page), a JSON snapshot of the queue,
// live encode progress over Server-Sent Events, the completion history
// with encode durations, and the Glossary's queue commands —
// Pause/Resume, Cancel, Re-arm, and Re-encode.
//
// The package composes the owning packages (queue, journal, inflight,
// discovery) and owns no state of its own — the aggregation seam ADR
// 0003 explicitly declined to create a second owner for. The queue owns
// job lifecycle, the tracker owns live progress, the journal owns
// completions, the planner owns durable-state semantics; every path
// derivation goes through discovery so the HTTP view can never drift
// from the worker's.
//
// There is no authentication, by decision: this is a LAN-only media
// server and the network is the trust boundary (ADR 0003, recorded in
// the README).
package api

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"time"

	"handbrake-batch/watcher/internal/discovery"
	"handbrake-batch/watcher/internal/inflight"
	"handbrake-batch/watcher/internal/journal"
	"handbrake-batch/watcher/internal/poller"
	"handbrake-batch/watcher/internal/queue"
	"handbrake-batch/watcher/internal/selection"
	"handbrake-batch/watcher/internal/state"
)

// Deps are the composed owners. All are required: the server is an
// observer with commands attached, never a second home for any of
// their state.
type Deps struct {
	Queue        *queue.Queue
	Journal      *journal.Journal
	Inflight     *inflight.Tracker
	Planner      *discovery.Planner
	Poller       *poller.Poller
	StabilitySec int
	// Paths owns every input/output derivation (ADR 0010) — the
	// command handlers derive final and staging paths through it so
	// they can never drift from the worker's.
	Paths *discovery.Paths
}

// Server serves the dashboard and the HTTP API. The zero value is not
// usable; call New.
type Server struct {
	deps Deps
}

// New creates a Server over the given owners.
func New(deps Deps) *Server {
	return &Server{deps: deps}
}

// Handler returns the routed HTTP handler: the embedded dashboard at
// /, the read surface under /api, and the queue commands as POSTs.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.servePage)
	mux.HandleFunc("GET /api/queue", s.serveQueue)
	mux.HandleFunc("GET /api/progress", s.serveProgress)
	mux.HandleFunc("GET /api/history", s.serveHistory)
	mux.HandleFunc("POST /api/pause", s.servePause)
	mux.HandleFunc("POST /api/resume", s.serveResume)
	mux.HandleFunc("POST /api/cancel", s.serveCancel)
	mux.HandleFunc("POST /api/rearm", s.serveRearm)
	mux.HandleFunc("POST /api/reencode", s.serveReencode)
	mux.HandleFunc("POST /api/hold", s.serveHold)
	mux.HandleFunc("POST /api/reorder", s.serveReorder)
	mux.HandleFunc("POST /api/forget", s.serveForget)
	return mux
}

// --- Read surface ---

//go:embed web/page.html
var pageHTML []byte

func (s *Server) servePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if _, err := w.Write(pageHTML); err != nil {
		log.Printf("warning: serving dashboard page failed: %v", err)
	}
}

// frame is the dashboard's whole world in one JSON object: the pause
// flag, the five metrics counts, and the queue split by status with
// live progress joined in — plus sources awaiting stability (newly
// arrived and still copying, or changed since last seen).
// /api/queue returns it once and /api/progress streams it every second
// — one derivation, both transports.
type frame struct {
	Paused   bool           `json:"paused"`
	Counts   counts         `json:"counts"`
	Running  []runView      `json:"running"`
	Awaiting []awaitingView `json:"awaiting"`
	Queued   []jobView      `json:"queued"`
	Parked   []jobView      `json:"parked"`
	// StartupSkipped is the startup-skip list (ADR 0009): files the
	// census recorded, parked-class but deliberately its own section —
	// the operator asked to see them distinctly, not mixed into the
	// parked rows. Re-arm releases an entry.
	StartupSkipped []jobView `json:"startup_skipped"`
}

type counts struct {
	Queued   int `json:"queued"`
	Running  int `json:"running"`
	Awaiting int `json:"awaiting"`
	Parked   int `json:"parked"`
	// StartupSkipped counts the startup-skip list (ADR 0009). The
	// skipped counter below stays the oracle's own telemetry — a
	// census mark never touches it.
	StartupSkipped int   `json:"startup_skipped"`
	Skipped        int64 `json:"skipped"`
}

// awaitingView is a discovered source inside its stability window. It
// will enter the queue and encode once it stops changing — a first-time
// copy still growing into the input tree lands here exactly like a
// changed source (issue #17: the mechanism is uniform; the old name
// "re-arming" told only the changed half). The poller owns the
// stability clock, so the entry carries the countdown (issue #18): the
// state used to be accurate but illegible — a file sat "still changing"
// for the whole window with no hint of when it would move.
type awaitingView struct {
	SourcePath    string `json:"source_path"`
	EligibleInSec int    `json:"eligible_in_sec"` // seconds until the stability window elapses; 0 = due now
}

// runView is one in-flight encode: the queue's running status joined
// with the tracker's live progress for the same source.
type runView struct {
	SourcePath      string  `json:"source_path"`
	FinalOutputPath string  `json:"final_output_path"`
	Progress        float64 `json:"progress"`
}

// jobView is a queued or parked job as the dashboard shows it.
type jobView struct {
	SourcePath string `json:"source_path"`
	Attempts   int    `json:"attempts"`
	LastError  string `json:"last_error,omitempty"`
	CreatedAt  int64  `json:"created_at"` // unix seconds
}

// frame derives the snapshot view from the owning packages. Queued
// and parked come from the queue; running comes from the tracker — the
// live truth of what is encoding, and the owner of progress anyway.
// The split matters for a re-encode queued behind a running job
// (issue #22): the queue entry goes pending mid-encode, so the queue's
// status alone would show the file as queued while it is visibly
// mid-encode; the tracker keeps Running truthful, and Queued hides the
// behind-cycle until the current run finishes.
func (s *Server) frame() frame {
	ready, parked := s.deps.Queue.Snapshot()
	f := frame{
		Paused:         s.deps.Queue.Paused(),
		Counts:         counts{Skipped: s.deps.Planner.SkipCount()},
		Running:        []runView{},
		Awaiting:       []awaitingView{},
		Queued:         []jobView{},
		Parked:         []jobView{},
		StartupSkipped: []jobView{},
	}

	for _, entry := range s.deps.Inflight.Snapshot() {
		f.Running = append(f.Running, runView{
			SourcePath:      entry.SourcePath,
			FinalOutputPath: entry.FinalOutputPath,
			Progress:        entry.Progress,
		})
	}

	// Sources awaiting stability, with the poller's countdown: the
	// stability clock is owned by the poller, so the read surface is
	// too (issue #18). Every unenqueued pending file shows — mid-copy
	// arrivals, changed sources, and files renamed into place (which
	// fire no change mark at all).
	now := time.Now()
	for source, stableAt := range s.deps.Poller.Awaiting() {
		remaining := s.deps.StabilitySec - int(now.Sub(stableAt).Seconds())
		if remaining < 0 {
			remaining = 0
		}
		f.Awaiting = append(f.Awaiting, awaitingView{SourcePath: source, EligibleInSec: remaining})
	}
	sort.Slice(f.Awaiting, func(i, j int) bool { return f.Awaiting[i].SourcePath < f.Awaiting[j].SourcePath })

	// Queued renders in dequeue order — FIFO by age with manual moves
	// applied (ADR 0004) — so the page's up/down buttons operate on
	// exactly the order the workers honor. Sources currently encoding
	// are excluded: their next cycle appears here when the current run
	// finishes, not while it is still in flight.
	pending := make([]queue.Job, 0, len(ready))
	for _, job := range ready {
		if job.Status != queue.StatusPending {
			continue
		}
		if _, inflight := s.deps.Inflight.Get(job.SourcePath); inflight {
			continue
		}
		pending = append(pending, job)
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].EnqueueSeq < pending[j].EnqueueSeq })
	for _, job := range pending {
		f.Queued = append(f.Queued, jobView{
			SourcePath: job.SourcePath,
			Attempts:   job.Attempts,
			LastError:  job.LastError,
			CreatedAt:  job.CreatedAt / int64(time.Second),
		})
	}
	for _, job := range parked {
		view := jobView{
			SourcePath: job.SourcePath,
			Attempts:   job.Attempts,
			LastError:  job.LastError,
			CreatedAt:  job.CreatedAt / int64(time.Second),
		}
		// The parked family splits at the display boundary (ADR 0009):
		// a startup skip rides the parked set but is the operator's
		// own blue section, never a failure row.
		if job.StartupSkip {
			f.StartupSkipped = append(f.StartupSkipped, view)
			continue
		}
		f.Parked = append(f.Parked, view)
	}

	f.Counts.Queued = len(f.Queued)
	f.Counts.Running = len(f.Running)
	f.Counts.Awaiting = len(f.Awaiting)
	f.Counts.Parked = len(f.Parked)
	f.Counts.StartupSkipped = len(f.StartupSkipped)
	sort.Slice(f.Running, func(i, j int) bool { return f.Running[i].SourcePath < f.Running[j].SourcePath })
	sort.Slice(f.Parked, func(i, j int) bool { return f.Parked[i].SourcePath < f.Parked[j].SourcePath })
	sort.Slice(f.StartupSkipped, func(i, j int) bool { return f.StartupSkipped[i].SourcePath < f.StartupSkipped[j].SourcePath })
	// Awaiting was sorted above; queued was built in seq order.
	return f
}

func (s *Server) serveQueue(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.frame())
}

// serveProgress streams the frame over Server-Sent Events: one frame
// immediately, then one per second. A ticker read of shared state —
// no channels, nothing on the encode path; a dashboard with zero
// clients changes nothing about encoding (ADR 0003).
func (s *Server) serveProgress(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		data, err := json.Marshal(s.frame())
		if err != nil {
			return
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return // client gone
		}
		flusher.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}

// historyEntry is one journal completion as the dashboard shows it.
type historyEntry struct {
	SourcePath  string    `json:"source_path"`
	OutputPath  string    `json:"output_path"`
	CompletedAt time.Time `json:"completed_at"`
	Witnessed   bool      `json:"witnessed"`
	DurationMs  int64     `json:"duration_ms"` // 0 = unknown (pre-ADR-0003 or inferred)
	// The encode's business logic (ADR 0017): absent on entries
	// predating the field — the modal shows "not recorded", never a
	// lie.
	Selection *journal.SelectionRecord `json:"selection,omitempty"`
	CLIArgs   []string                  `json:"cli_args,omitempty"`
}

type historyResponse struct {
	Entries       []historyEntry `json:"entries"`
	AvgDurationMs int64          `json:"avg_duration_ms"` // mean over entries with a duration; 0 = none
}

func (s *Server) serveHistory(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 100 {
		limit = 100
	}

	records := s.deps.Journal.Recent(limit)
	resp := historyResponse{Entries: []historyEntry{}}
	var total, withDuration int64
	for _, rec := range records {
		resp.Entries = append(resp.Entries, historyEntry{
			SourcePath:  rec.SourcePath,
			OutputPath:  rec.OutputPath,
			CompletedAt: rec.CompletedAt,
			Witnessed:   rec.Witnessed,
			DurationMs:  rec.DurationMs,
			Selection:  rec.Selection,
			CLIArgs:    rec.CLIArgs,
		})
		if rec.DurationMs > 0 {
			total += rec.DurationMs
			withDuration++
		}
	}
	if withDuration > 0 {
		resp.AvgDurationMs = total / withDuration
	}
	writeJSON(w, http.StatusOK, resp)
}

// --- Queue commands ---

// holdReason is the durable marker and the parked list's display reason
// for an operator Hold (ADR 0004). Written here, read everywhere else
// from the sidecar — one home.
const holdReason = "held by operator"

// serveHold parks a pending job without spending an attempt (ADR 0004:
// Hold — "do not encode this until I say") and writes the durable
// half: the held sidecar that outlasts restarts and blocks re-arm. The
// parked list shows the reason; the existing Re-arm releases by
// removing the sidecar.
func (s *Server) serveHold(w http.ResponseWriter, r *http.Request) {
	var body sourcePathBody
	if !decodeBody(w, r, &body) {
		return
	}
	// The mapping guard (ADR 0010) runs before any mutation: a held
	// sidecar at a path the rules push outside the output tree would
	// both write there and resurrect the hold on every restart.
	if !s.mappable(body.SourcePath) {
		s.refuseUnmappable(w, body.SourcePath)
		return
	}
	job, ok := s.deps.Queue.MarkHeld(body.SourcePath, holdReason)
	if !ok {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "not a queued job — running encodes take Cancel; parked jobs are already parked",
		})
		return
	}
	rel := s.deps.Paths.Relative(body.SourcePath)
	final := s.deps.Paths.Final(rel)
	if err := state.Save(s.deps.Paths.Sidecar(final), &state.FailureRecord{
		SourcePath: body.SourcePath,
		Attempts:   job.Attempts,
		LastError:  holdReason,
		LastFailed: state.Now().Format(time.RFC3339),
		Held:       true,
	}); err != nil {
		log.Printf("warning: writing held sidecar failed: file=%s err=%v", body.SourcePath, err)
	}
	log.Printf("hold by operator command: file=%s attempts=%d", body.SourcePath, job.Attempts)
	writeJSON(w, http.StatusOK, map[string]string{"status": "held"})
}

// reorderBody is the manual-ordering command: a queued job and where
// it goes.
type reorderBody struct {
	SourcePath string `json:"source_path"`
	Direction  string `json:"direction"` // "up" | "down" | "top" | "bottom"
}

// serveReorder moves a queued job within the FIFO order (ADR 0004).
// Direction-based so the buttons stay trivial; a future drag handle
// posts the same route.
func (s *Server) serveReorder(w http.ResponseWriter, r *http.Request) {
	var body reorderBody
	if !decodeBody(w, r, &body) {
		return
	}
	var moved bool
	switch body.Direction {
	case "up":
		moved = s.deps.Queue.MoveUp(body.SourcePath)
	case "down":
		moved = s.deps.Queue.MoveDown(body.SourcePath)
	case "top":
		moved = s.deps.Queue.MoveTop(body.SourcePath)
	case "bottom":
		moved = s.deps.Queue.MoveBottom(body.SourcePath)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "direction must be \"up\", \"down\", \"top\", or \"bottom\""})
		return
	}
	if !moved {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such queued job, or already at that end"})
		return
	}
	log.Printf("reorder by operator command: file=%s direction=%s", body.SourcePath, body.Direction)
	writeJSON(w, http.StatusOK, map[string]string{"status": "moved"})
}

func (s *Server) servePause(w http.ResponseWriter, r *http.Request) {
	s.deps.Queue.Pause()
	log.Printf("queue paused by operator command")
	writeJSON(w, http.StatusOK, map[string]string{"status": "paused"})
}

func (s *Server) serveResume(w http.ResponseWriter, r *http.Request) {
	s.deps.Queue.Resume()
	log.Printf("queue resumed by operator command")
	writeJSON(w, http.StatusOK, map[string]string{"status": "resumed"})
}

// sourcePathBody is the request shape of the per-job commands.
type sourcePathBody struct {
	SourcePath string `json:"source_path"`
}

// outputPathBody identifies a completed job by its published output —
// the journal's native key.
type outputPathBody struct {
	OutputPath string `json:"output_path"`
	// Overrides is the one-shot encode instruction (ADR 0018):
	// subtitle mode and/or audio track, applied to this re-encode
	// only. Absent = as before.
	Overrides *selection.Override `json:"overrides"`
}

func (s *Server) serveCancel(w http.ResponseWriter, r *http.Request) {
	var body sourcePathBody
	if !decodeBody(w, r, &body) {
		return
	}
	if !s.deps.Inflight.Cancel(body.SourcePath) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no running encode for that source"})
		return
	}
	log.Printf("cancel by operator command: file=%s", body.SourcePath)
	writeJSON(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

func (s *Server) serveRearm(w http.ResponseWriter, r *http.Request) {
	var body sourcePathBody
	if !decodeBody(w, r, &body) {
		return
	}
	// The mapping guard (ADR 0010) runs before the queue mutation: a
	// re-armed job would encode to its mapped path, and a failure
	// sidecar would be written there.
	if !s.mappable(body.SourcePath) {
		s.refuseUnmappable(w, body.SourcePath)
		return
	}
	if !s.deps.Queue.Rearm(body.SourcePath) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no parked job for that source"})
		return
	}
	// Re-arm clears whatever failure record survives against the final
	// output — the same semantics as a source-change re-arm in the
	// planner, so a restart cannot resurrect the parked state.
	rel := s.deps.Paths.Relative(body.SourcePath)
	if err := state.Remove(s.deps.Paths.Sidecar(s.deps.Paths.Final(rel))); err != nil {
		log.Printf("warning: clearing sidecar on re-arm failed: file=%s err=%v", body.SourcePath, err)
	}
	log.Printf("re-arm by operator command: file=%s", body.SourcePath)
	writeJSON(w, http.StatusOK, map[string]string{"status": "rearmed"})
}

func (s *Server) serveReencode(w http.ResponseWriter, r *http.Request) {
	var body outputPathBody
	if !decodeBody(w, r, &body) {
		return
	}
	rec, ok := s.deps.Journal.Get(body.OutputPath)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no completion recorded for that output"})
		return
	}
	if _, err := os.Stat(rec.SourcePath); err != nil {
		writeJSON(w, http.StatusGone, map[string]string{"error": "source file no longer exists"})
		return
	}

	// A re-encode of a source that is currently encoding queues a
	// fresh cycle BEHIND the running one (issue #22): the running job
	// finishes (its teardown removes only its own running entry — the
	// WS3 race fix), and the fresh cycle encodes after it. The frame
	// keeps the two honest: Running reads the tracker, Queued hides a
	// cycle whose source is still in flight.
	// Fresh encode, fresh budget (GLOSSARY: Re-encode), replacing the
	// existing output via the usual atomic publish. Any failure record
	// against this output dies with the command, matching the
	// planner's re-arm semantics.
	rel := s.deps.Paths.Relative(rec.SourcePath)
	// The mapping guard (ADR 0010): rules may have changed since this
	// completion was journaled, and the fresh cycle must not encode —
	// nor write its failure records — at a path the current rules push
	// outside the output tree.
	if !s.mappable(rec.SourcePath) {
		s.refuseUnmappable(w, rec.SourcePath)
		return
	}
	processing := s.deps.Paths.Processing(rel)
	if err := state.Remove(s.deps.Paths.Sidecar(s.deps.Paths.Final(rel))); err != nil {
		log.Printf("warning: clearing sidecar on re-encode failed: file=%s err=%v", rec.SourcePath, err)
	}
	s.deps.Queue.EnqueueWith(rec.SourcePath, processing, rel, true, body.Overrides)
	log.Printf("re-encode by operator command: file=%s output=%s", rec.SourcePath, body.OutputPath)
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued", "source_path": rec.SourcePath})
}

// serveForget removes a queued or parked job whose output already
// exists (issue #28): the pending cycle is dropped because the
// existing output STANDS as the completion for the source's current
// state. The sidecar dies with the cycle — a held job must not
// resurrect as parked after a restart — and when the journal does not
// already vouch the current source fingerprint, an inferred-style
// entry records it, so the skip oracle keeps the job gone across
// restarts and rescans until the source changes again. An unchanged
// source gets no new entry: the oracle already skips it, and
// re-appending would downgrade a witnessed record to inferred.
// Nothing is deleted from disk.
func (s *Server) serveForget(w http.ResponseWriter, r *http.Request) {
	var body sourcePathBody
	if !decodeBody(w, r, &body) {
		return
	}
	// The mapping guard (ADR 0010): Forget writes a sidecar clear and
	// a journal entry at the mapped final path — a rule that maps this
	// source outside the output tree makes both unwritable, and the
	// drop must not half-happen.
	if !s.mappable(body.SourcePath) {
		s.refuseUnmappable(w, body.SourcePath)
		return
	}
	rel := s.deps.Paths.Relative(body.SourcePath)
	final := s.deps.Paths.Final(rel)

	// Scope: previously-encoded jobs only — the published output is
	// the end-state this command banks on. A never-encoded file still
	// needs its encode; "forgetting" it would just hide it.
	if _, err := os.Stat(final); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "no published output — Forget is for already-encoded files",
		})
		return
	}
	if !s.deps.Queue.Remove(body.SourcePath) {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "not a queued or parked job — running encodes take Cancel",
		})
		return
	}
	if err := state.Remove(s.deps.Paths.Sidecar(final)); err != nil {
		log.Printf("warning: clearing sidecar on forget failed: file=%s err=%v", body.SourcePath, err)
	}
	if info, err := os.Stat(body.SourcePath); err == nil {
		if rec, ok := s.deps.Journal.Get(final); !ok || !rec.Matches(body.SourcePath, info.Size(), info.ModTime()) {
			if err := s.deps.Journal.Append(journal.Record{
				SourcePath:    body.SourcePath,
				OutputPath:    final,
				SourceSize:    info.Size(),
				SourceModTime: info.ModTime(),
				Witnessed:     false, // inferred-style: the output stands; this watcher did not produce it for this source state
			}); err != nil {
				log.Printf("warning: journaling forget failed: file=%s err=%v", body.SourcePath, err)
			}
		}
	} else {
		log.Printf("warning: forgot a job whose source vanished: file=%s err=%v", body.SourcePath, err)
	}
	log.Printf("forget by operator command: file=%s output=%s", body.SourcePath, final)
	writeJSON(w, http.StatusOK, map[string]string{"status": "forgotten"})
}

// --- Plumbing ---

// mappable reports whether the current OUTPUT_MAPPINGS rules keep a
// source inside the output tree (ADR 0010). The command handlers
// check before any mutation, mirroring the planner's classification
// guard: an unmappable file gets no queue change, no sidecar, no
// journal entry.
func (s *Server) mappable(sourcePath string) bool {
	rel := s.deps.Paths.Relative(sourcePath)
	_, ok := s.deps.Paths.OutputRel(rel)
	return ok
}

// refuseUnmappable answers a command whose mapped path would escape
// the output tree: 409, naming the fix, exactly like the other
// state-conflict refusals.
func (s *Server) refuseUnmappable(w http.ResponseWriter, sourcePath string) {
	log.Printf("refusing command: OUTPUT_MAPPINGS maps it outside the output tree: file=%s", sourcePath)
	writeJSON(w, http.StatusConflict, map[string]string{
		"error": "the configured OUTPUT_MAPPINGS map this source outside the output tree — fix the rule",
	})
}

// decodeBody reads a small JSON request body into v, answering 400 on
// malformed input.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unreadable body"})
		return false
	}
	if err := json.Unmarshal(data, v); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "malformed JSON body"})
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("warning: writing API response failed: %v", err)
	}
}
