package api

import (
	"fmt"
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"handbrake-batch/watcher/internal/config"
	"handbrake-batch/watcher/internal/discovery"
	"handbrake-batch/watcher/internal/inflight"
	"handbrake-batch/watcher/internal/journal"
	"handbrake-batch/watcher/internal/poller"
	"handbrake-batch/watcher/internal/queue"
	"handbrake-batch/watcher/internal/state"
)

// newServer wires a Server over temp trees and starts it serving. The
// returned pieces are the owning objects the handlers compose.
func newServer(t *testing.T) (*httptest.Server, *queue.Queue, *inflight.Tracker, *journal.Journal, string, string, *discovery.Planner, *poller.Poller) {
	t.Helper()
	input, output := t.TempDir(), t.TempDir()
	processing := filepath.Join(output, ".processing")

	jrnl, err := journal.Open(filepath.Join(output, ".history.jsonl"), 100)
	if err != nil {
		t.Fatalf("journal.Open: %v", err)
	}
	q := queue.NewQueue()
	tr := inflight.New()
	// No poller loop runs in these tests; the planner supplies the
	// skip counter and the poller supplies the awaiting-stability list
	// (seeded via ScanExisting where a test needs it).
	paths := discovery.NewPaths(input, output, processing)
	planner := discovery.New(paths, 3, jrnl, q)
	pllr := poller.New(input, 3, false, nil, nil)

	s := New(Deps{
		Queue:        q,
		Journal:      jrnl,
		Inflight:     tr,
		Planner:      planner,
		Poller:       pllr,
		StabilitySec: 3,
		Paths:        paths,
	})
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, q, tr, jrnl, input, output, planner, pllr
}

// getJSON fetches path and decodes the response body into v.
func getJSON(t *testing.T, url string, v any) *http.Response {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("decode %s: %v", url, err)
	}
	return resp
}

// postJSON posts body to path and decodes the response into v.
func postJSON(t *testing.T, url, body string, v any) *http.Response {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	if v != nil {
		if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
			t.Fatalf("decode %s: %v", url, err)
		}
	}
	return resp
}

func TestDashboardPageServedAtRoot(t *testing.T) {
	ts, _, _, _, _, _, _, _ := newServer(t)

	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html", ct)
	}
	page, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(page), "handbrake-batch") {
		t.Error("served page does not look like the dashboard")
	}

	// Command buttons must ride data-attributes + the delegated
	// listener. Interpolating file paths into inline onclick JS died
	// on apostrophes — "Don't Look Up" killed every button on its row
	// (issue #16) — and HTML-escaping cannot fix a JS string, because
	// the attribute decoder runs before the JS engine. Pin the shape.
	if strings.Contains(string(page), `onclick="post(`) {
		t.Error("the page builds command handlers by interpolating paths into inline JS — the issue #16 class")
	}
	for _, cmd := range []string{"cancel", "hold", "rearm", "forget", "reencode", "reorder"} {
		if !strings.Contains(string(page), `data-cmd="`+cmd+`"`) {
			t.Errorf("the delegated listener has no %q command button", cmd)
		}
	}

	// Command failures must not read as success (issue #23): the
	// error-flash style has to exist for the failure paths to use.
	if !strings.Contains(string(page), ".flash.err") {
		t.Error("the page lost its error-flash style — command failures would read as success")
	}

	// Icons are inline SVG, not symbol-font glyphs (issue #26): the
	// double-triangle codepoints rendered as unrelated objects on
	// boxes without the right font.
	if !strings.Contains(string(page), "<svg") {
		t.Error("the page lost its inline SVG icons")
	}
	if strings.Contains(string(page), "&#9971") || strings.Contains(string(page), "&#9972") {
		t.Error("the page still references the double-arrow Unicode entities that rendered as other objects")
	}

	// Press-aware rendering (issue #27): the per-second DOM rebuild
	// swallowed mid-click presses — clicks dispatched on the common
	// ancestor and no command fired at all.
	if !strings.Contains(string(page), "deferredFrame") || !strings.Contains(string(page), "setHTML") {
		t.Error("the page lost its press-aware, diff-skipped rendering")
	}
}

func TestQueueFrameJoinsStatusAndProgress(t *testing.T) {
	ts, q, tr, _, input, output, _, _ := newServer(t)

	source := filepath.Join(input, "movie.mkv")
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	processing := filepath.Join(output, ".processing")

	// One running job, one queued, one parked at max=1.
	q.Enqueue(source, filepath.Join(processing, "movie.m4v"), "movie.mkv", false)
	q.Dequeue()
	q.Enqueue(filepath.Join(input, "b.mkv"), filepath.Join(processing, "b.m4v"), "b.mkv", false)
	q.Enqueue(filepath.Join(input, "c.mkv"), filepath.Join(processing, "c.m4v"), "c.mkv", false)
	q.MarkFailed(filepath.Join(input, "c.mkv"), "boom", 1)

	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr.Start(inflight.Entry{
		SourcePath:      source,
		FinalOutputPath: filepath.Join(output, "movie.m4v"),
	}, cancel)
	tr.SetProgress(source, 45.5)

	var f frame
	getJSON(t, ts.URL+"/api/queue", &f)

	if f.Paused {
		t.Error("Paused = true on a fresh queue")
	}
	if f.Counts.Queued != 1 || f.Counts.Running != 1 || f.Counts.Parked != 1 {
		t.Errorf("counts = %+v, want queued=1 running=1 parked=1", f.Counts)
	}
	if len(f.Running) != 1 || f.Running[0].SourcePath != source {
		t.Fatalf("running = %+v, want the dequeued job", f.Running)
	}
	if f.Running[0].Progress != 45.5 {
		t.Errorf("running progress = %v, want the tracker's 45.5", f.Running[0].Progress)
	}
	if f.Running[0].FinalOutputPath != filepath.Join(output, "movie.m4v") {
		t.Errorf("running final_output_path = %q", f.Running[0].FinalOutputPath)
	}
	if len(f.Queued) != 1 || f.Queued[0].SourcePath != filepath.Join(input, "b.mkv") {
		t.Errorf("queued = %+v, want b.mkv", f.Queued)
	}
	if len(f.Parked) != 1 || f.Parked[0].Attempts != 1 || f.Parked[0].LastError != "boom" {
		t.Errorf("parked = %+v, want c.mkv with attempts=1 and its error", f.Parked)
	}
}

func TestQueueFrameListsAwaitingSources(t *testing.T) {
	ts, _, _, _, input, _, _, pllr := newServer(t)
	source := filepath.Join(input, "movie.mkv")
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}

	// A file whose last change predates the window is already eligible
	// (issue #25): it does not pass through the section — not at
	// startup, not ever. Its mtime settled the window long ago.
	aged := filepath.Join(input, "aged.mkv")
	if err := os.WriteFile(aged, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(aged, old, old); err != nil {
		t.Fatal(err)
	}

	// Discovery: the poller's stability clock is the awaiting surface
	// (issue #18) — a newly arrived file shows with its countdown to
	// eligibility, instead of sitting in a mystery section.
	if err := pllr.ScanExisting(nil, nil); err != nil {
		t.Fatalf("ScanExisting: %v", err)
	}

	var f frame
	getJSON(t, ts.URL+"/api/queue", &f)
	if f.Counts.Awaiting != 1 || len(f.Awaiting) != 1 || f.Awaiting[0].SourcePath != source {
		t.Fatalf("frame awaiting = %+v (count %d), want only the fresh source", f.Awaiting, f.Counts.Awaiting)
	}
	if f.Awaiting[0].EligibleInSec < 0 || f.Awaiting[0].EligibleInSec > 3 {
		t.Errorf("eligible_in_sec = %d, want inside the 3s window", f.Awaiting[0].EligibleInSec)
	}
	// Deliberately not counted as queued: the stability window exists
	// precisely because the file is not ready to encode.
	if f.Counts.Queued != 0 {
		t.Errorf("counts.Queued = %d, want 0 — an awaiting source is not queued", f.Counts.Queued)
	}
}

func TestPauseResumeCommandsGateDequeue(t *testing.T) {
	ts, q, _, _, input, output, _, _ := newServer(t)

	q.Enqueue(filepath.Join(input, "movie.mkv"), filepath.Join(output, ".processing", "movie.m4v"), "movie.mkv", false)

	var status map[string]string
	if resp := postJSON(t, ts.URL+"/api/pause", `{}`, &status); resp.StatusCode != http.StatusOK || status["status"] != "paused" {
		t.Fatalf("pause = %d %v, want 200 paused", resp.StatusCode, status)
	}
	if !q.Paused() || q.Dequeue() != nil {
		t.Fatal("queue still hands out jobs while paused")
	}
	var f frame
	getJSON(t, ts.URL+"/api/queue", &f)
	if !f.Paused {
		t.Error("frame says not paused after the pause command")
	}

	if resp := postJSON(t, ts.URL+"/api/resume", `{}`, &status); resp.StatusCode != http.StatusOK || status["status"] != "resumed" {
		t.Fatalf("resume = %d %v, want 200 resumed", resp.StatusCode, status)
	}
	if q.Paused() {
		t.Fatal("queue still paused after resume")
	}
	if job := q.Dequeue(); job == nil {
		t.Fatal("pending job did not become dequeuable after resume")
	}

	// Method guards come free with pattern routing.
	if resp, err := http.Get(ts.URL + "/api/pause"); err != nil || resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /api/pause = %v %d, want 405", err, resp.StatusCode)
	}
}

func TestProgressStreamEmitsFramesAndEndsOnDisconnect(t *testing.T) {
	ts, _, _, _, _, _, _, _ := newServer(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/progress", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/progress: %v", err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}

	// The first frame is immediate: one "data: {...}" line plus the
	// event terminator.
	br := bufio.NewReader(resp.Body)
	line, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("reading first frame: %v", err)
	}
	if !strings.HasPrefix(line, "data: ") {
		t.Fatalf("first line = %q, want an SSE data frame", line)
	}
	var f frame
	if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(line, "data: "), "\n")), &f); err != nil {
		t.Fatalf("frame does not parse: %v", err)
	}
	if f.Counts.Queued != 0 {
		t.Errorf("empty-queue frame counts = %+v", f.Counts)
	}
	if _, err := br.ReadString('\n'); err != nil {
		t.Fatalf("frame terminator missing: %v", err)
	}

	// A disconnected client must not leak the handler goroutine.
	cancel()
	done := make(chan struct{})
	go func() {
		io.Copy(io.Discard, resp.Body)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("SSE handler did not return after the client went away")
	}
}

func TestCancelCommandSignalsOperatorStop(t *testing.T) {
	ts, _, tr, _, input, _, _, _ := newServer(t)
	source := filepath.Join(input, "movie.mkv")

	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr.Start(inflight.Entry{SourcePath: source}, cancel)

	var status map[string]string
	if resp := postJSON(t, ts.URL+"/api/cancel", `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusOK || status["status"] != "cancelled" {
		t.Fatalf("cancel = %d %v, want 200 cancelled", resp.StatusCode, status)
	}
	if !tr.OperatorCancelled(source) {
		t.Error("command cancel did not mark the tracker entry")
	}

	// Idempotent while the worker still owns the teardown: the entry
	// survives until the worker finishes the job.
	if resp := postJSON(t, ts.URL+"/api/cancel", `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusOK {
		t.Fatalf("second cancel = %d, want 200 (stop already in motion)", resp.StatusCode)
	}

	// Once the worker is done, there is nothing to cancel.
	tr.Finish(source)
	if resp := postJSON(t, ts.URL+"/api/cancel", `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("cancel after finish = %d, want 404", resp.StatusCode)
	}

	if resp := postJSON(t, ts.URL+"/api/cancel", `{"source_path":"`+filepath.Join(input, "gone.mkv")+`"}`, &status); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("cancel of an unknown source = %d, want 404", resp.StatusCode)
	}
}

func TestRearmCommandUnparksAndClearsSidecar(t *testing.T) {
	ts, q, _, _, input, output, _, _ := newServer(t)
	source := filepath.Join(input, "movie.mkv")
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	final := discovery.FinalOutputPath(output, "movie.mkv")

	q.Enqueue(source, filepath.Join(output, ".processing", "movie.m4v"), "movie.mkv", false)
	q.MarkFailed(source, "boom", 1) // parks at max=1
	if err := state.Save(state.SidecarPath(final), &state.FailureRecord{SourcePath: source, Attempts: 1}); err != nil {
		t.Fatal(err)
	}

	var status map[string]string
	if resp := postJSON(t, ts.URL+"/api/rearm", `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusOK || status["status"] != "rearmed" {
		t.Fatalf("rearm = %d %v, want 200 rearmed", resp.StatusCode, status)
	}
	if job := q.Dequeue(); job == nil || job.Attempts != 0 {
		t.Fatalf("re-armed job = %+v, want dequeuable with a fresh budget", job)
	}
	if _, err := os.Stat(state.SidecarPath(final)); !os.IsNotExist(err) {
		t.Error("re-arm left the sidecar behind; a restart would resurrect the parked state")
	}

	if resp := postJSON(t, ts.URL+"/api/rearm", `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("rearm with nothing parked = %d, want 404", resp.StatusCode)
	}
}

func TestReencodeCommand(t *testing.T) {
	ts, q, tr, jrnl, input, output, _, _ := newServer(t)
	source := filepath.Join(input, "movie.mkv")
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	final := discovery.FinalOutputPath(output, "movie.mkv")
	if err := jrnl.Append(journal.Record{
		SourcePath: source, OutputPath: final,
		SourceSize: 6, SourceModTime: time.Now(), Witnessed: true, DurationMs: 1500,
	}); err != nil {
		t.Fatal(err)
	}

	// Happy path: re-enqueued with a fresh budget.
	var status map[string]string
	if resp := postJSON(t, ts.URL+"/api/reencode", `{"output_path":"`+final+`"}`, &status); resp.StatusCode != http.StatusAccepted || status["status"] != "queued" {
		t.Fatalf("reencode = %d %v, want 202 queued", resp.StatusCode, status)
	}
	job := q.Dequeue()
	if job == nil || job.SourcePath != source {
		t.Fatalf("re-encode enqueued %+v, want the journaled source", job)
	}
	if job.Attempts != 0 {
		t.Errorf("re-encode attempts = %d, want a fresh budget", job.Attempts)
	}
	q.MarkDone(source)

	// A failure record against the output dies with the command —
	// same semantics as the planner's re-arm.
	q.MarkCancelled(source, "cancelled by operator")
	if err := state.Save(state.SidecarPath(final), &state.FailureRecord{SourcePath: source, Attempts: 3}); err != nil {
		t.Fatal(err)
	}
	if resp := postJSON(t, ts.URL+"/api/reencode", `{"output_path":"`+final+`"}`, &status); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("reencode over a parked job = %d, want 202", resp.StatusCode)
	}
	if _, err := os.Stat(state.SidecarPath(final)); !os.IsNotExist(err) {
		t.Error("re-encode left a failure record behind")
	}
	if job := q.Dequeue(); job == nil || job.Attempts != 0 {
		t.Fatalf("re-encode of a parked job = %+v, want re-enqueued fresh", job)
	}
	q.MarkDone(source)

	// Unknown output: the journal is the identity oracle.
	if resp := postJSON(t, ts.URL+"/api/reencode", `{"output_path":"`+filepath.Join(output, "nope.m4v")+`"}`, &status); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("reencode of an unknown output = %d, want 404", resp.StatusCode)
	}

	// Vanished source: a re-encode needs the source to exist.
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if resp := postJSON(t, ts.URL+"/api/reencode", `{"output_path":"`+final+`"}`, &status); resp.StatusCode != http.StatusGone {
		t.Fatalf("reencode with a vanished source = %d, want 410", resp.StatusCode)
	}

	// A re-encode of a source that is CURRENTLY encoding queues behind
	// it (issue #22): no more 409. The fresh cycle is pending; the
	// tracker keeps the current run in Running; the queued list hides
	// the behind-cycle until the current run finishes.
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr.Start(inflight.Entry{SourcePath: source}, cancel)
	if resp := postJSON(t, ts.URL+"/api/reencode", `{"output_path":"`+final+`"}`, &status); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("reencode while running = %d %v, want 202 (queued behind)", resp.StatusCode, status)
	}
	ready, _ := q.Snapshot()
	if len(ready) != 1 || ready[0].Status != queue.StatusPending || ready[0].Attempts != 0 {
		t.Fatalf("re-encode while running left %+v, want a fresh pending cycle", ready)
	}
	var f frame
	getJSON(t, ts.URL+"/api/queue", &f)
	if len(f.Running) != 1 || f.Running[0].SourcePath != source {
		t.Fatalf("running = %+v, want the tracker's in-flight encode", f.Running)
	}
	if len(f.Queued) != 0 || f.Counts.Queued != 0 {
		t.Fatalf("queued = %+v, want the behind-cycle hidden while its source runs", f.Queued)
	}
	if f.Counts.Running != 1 {
		t.Errorf("counts.Running = %d, want 1", f.Counts.Running)
	}

	// The old job's teardown removes only its RUNNING entry (the WS3
	// race fix): the queued-behind cycle survives it and encodes after.
	q.MarkDone(source)
	ready, _ = q.Snapshot()
	if len(ready) != 1 || ready[0].Status != queue.StatusPending {
		t.Fatalf("teardown consumed the queued-behind cycle: %+v", ready)
	}
}

func TestHistoryEndpointReturnsNewestWithAverage(t *testing.T) {
	ts, _, _, jrnl, input, output, _, _ := newServer(t)

	appendRec := func(name string, dur int64) {
		if err := jrnl.Append(journal.Record{
			SourcePath: filepath.Join(input, name+".mkv"),
			OutputPath: filepath.Join(output, name+".m4v"),
			SourceSize: 1,
			Witnessed:  true,
			DurationMs: dur,
		}); err != nil {
			t.Fatal(err)
		}
	}
	appendRec("a", 1000)
	appendRec("b", 3000)
	appendRec("c", 0) // pre-ADR-0003-style entry: duration unknown

	var h historyResponse
	getJSON(t, ts.URL+"/api/history", &h)
	if len(h.Entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(h.Entries))
	}
	if base := filepath.Base(h.Entries[0].OutputPath); base != "c.m4v" {
		t.Errorf("newest entry = %q, want c.m4v first", base)
	}
	if h.Entries[0].DurationMs != 0 {
		t.Errorf("legacy entry duration = %d, want 0 (unknown)", h.Entries[0].DurationMs)
	}
	if h.AvgDurationMs != 2000 { // mean over entries with a duration only
		t.Errorf("avg_duration_ms = %d, want 2000", h.AvgDurationMs)
	}

	// limit bounds the window; out-of-range values clamp.
	getJSON(t, ts.URL+"/api/history?limit=1", &h)
	if len(h.Entries) != 1 || filepath.Base(h.Entries[0].OutputPath) != "c.m4v" {
		t.Fatalf("limit=1 returned %+v", h.Entries)
	}
	getJSON(t, ts.URL+"/api/history?limit=0", &h)
	if len(h.Entries) != 1 {
		t.Fatalf("limit=0 returned %d entries, want the clamp to 1", len(h.Entries))
	}
	getJSON(t, ts.URL+"/api/history?limit=9999", &h)
	if len(h.Entries) != 3 {
		t.Fatalf("limit=9999 returned %d entries, want all 3 (cap only bounds)", len(h.Entries))
	}
}

func TestMethodGuardsRejectWrongVerbs(t *testing.T) {
	ts, _, _, _, _, _, _, _ := newServer(t)

	for _, path := range []string{"/api/pause", "/api/resume", "/api/cancel", "/api/rearm", "/api/reencode"} {
		if resp, err := http.Get(ts.URL + path); err != nil || resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("GET %s = %v %d, want 405", path, err, resp.StatusCode)
		}
	}
	if resp, err := http.Post(ts.URL+"/api/queue", "application/json", strings.NewReader("{}")); err != nil || resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /api/queue = %v %d, want 405", err, resp.StatusCode)
	}
}

func TestHoldCommandParksPendingDurably(t *testing.T) {
	ts, q, _, _, input, output, _, _ := newServer(t)
	source := filepath.Join(input, "movie.mkv")
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}

	// One running job and one pending: Hold is for the pending one.
	q.Enqueue(source, filepath.Join(output, ".processing", "movie.m4v"), "movie.mkv", false)
	q.Enqueue(filepath.Join(input, "b.mkv"), filepath.Join(output, ".processing", "b.m4v"), "b.mkv", false)
	q.Dequeue() // movie.mkv running

	var status map[string]string
	if resp := postJSON(t, ts.URL+"/api/hold", `{"source_path":"`+filepath.Join(input, "b.mkv")+`"}`, &status); resp.StatusCode != http.StatusOK || status["status"] != "held" {
		t.Fatalf("hold = %d %v, want 200 held", resp.StatusCode, status)
	}

	// The durable half: the sidecar carries the held flag, so the
	// restart rule restores it as parked regardless of budget.
	heldRec, err := state.Load(state.SidecarPath(discovery.FinalOutputPath(output, "b.mkv")))
	if err != nil {
		t.Fatalf("no held sidecar for b.mkv: %v", err)
	}
	if !heldRec.Held || heldRec.LastError != "held by operator" {
		t.Fatalf("held sidecar = %+v, want Held with the reason", heldRec)
	}

	// The parked list shows the reason (the frame rides jobView.LastError).
	var f frame
	getJSON(t, ts.URL+"/api/queue", &f)
	if len(f.Parked) != 1 || f.Parked[0].SourcePath != filepath.Join(input, "b.mkv") || f.Parked[0].LastError != "held by operator" {
		t.Fatalf("parked view = %+v, want b.mkv held by operator", f.Parked)
	}

	// Running and unknown refuse.
	if resp := postJSON(t, ts.URL+"/api/hold", `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusConflict {
		t.Fatalf("hold of a running job = %d, want 409 (Cancel's job)", resp.StatusCode)
	}
	if resp := postJSON(t, ts.URL+"/api/hold", `{"source_path":"`+filepath.Join(input, "nope.mkv")+`"}`, &status); resp.StatusCode != http.StatusConflict {
		t.Fatalf("hold of an unknown source = %d, want 409", resp.StatusCode)
	}

	// Release is the existing Re-arm: sidecar gone, fresh budget back
	// in the queue.
	if resp := postJSON(t, ts.URL+"/api/rearm", `{"source_path":"`+filepath.Join(input, "b.mkv")+`"}`, &status); resp.StatusCode != http.StatusOK {
		t.Fatalf("rearm after hold = %d, want 200", resp.StatusCode)
	}
	if _, err := state.Load(state.SidecarPath(discovery.FinalOutputPath(output, "b.mkv"))); !os.IsNotExist(err) {
		t.Errorf("re-arm left the held sidecar: %v", err)
	}
}

func TestReorderCommandAndFrameOrderMatchesDequeue(t *testing.T) {
	ts, q, _, _, input, output, _, _ := newServer(t)
	processing := filepath.Join(output, ".processing")
	a, b, c := filepath.Join(input, "a.mkv"), filepath.Join(input, "b.mkv"), filepath.Join(input, "c.mkv")
	q.Enqueue(a, filepath.Join(processing, "a.m4v"), "a.mkv", false)
	q.Enqueue(b, filepath.Join(processing, "b.m4v"), "b.mkv", false)
	q.Enqueue(c, filepath.Join(processing, "c.m4v"), "c.mkv", false)

	var status map[string]string
	if resp := postJSON(t, ts.URL+"/api/reorder", `{"source_path":"`+c+`","direction":"up"}`, &status); resp.StatusCode != http.StatusOK || status["status"] != "moved" {
		t.Fatalf("reorder up = %d %v, want 200 moved", resp.StatusCode, status)
	}

	// The frame's queued list is the dequeue order: what the buttons
	// show is what the workers honor.
	var f frame
	getJSON(t, ts.URL+"/api/queue", &f)
	gotOrder := []string{}
	for _, job := range f.Queued {
		gotOrder = append(gotOrder, filepath.Base(job.SourcePath))
	}
	wantOrder := []string{"a.mkv", "c.mkv", "b.mkv"}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("frame queued order = %v, want %v (display must equal dequeue order)", gotOrder, wantOrder)
		}
	}
	for i, want := range []string{a, c, b} {
		job := q.Dequeue()
		if job == nil || job.SourcePath != want {
			t.Fatalf("Dequeue #%d = %+v, want %q — the frame lied about the order", i, job, want)
		}
		q.MarkDone(want)
	}

	// Boundaries and validation.
	q.Enqueue(a, filepath.Join(processing, "a.m4v"), "a.mkv", false)
	if resp := postJSON(t, ts.URL+"/api/reorder", `{"source_path":"`+a+`","direction":"up"}`, &status); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("reorder past the top = %d, want 404", resp.StatusCode)
	}
	if resp := postJSON(t, ts.URL+"/api/reorder", `{"source_path":"`+a+`","direction":"sideways"}`, &status); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad direction = %d, want 400", resp.StatusCode)
	}
	if resp := postJSON(t, ts.URL+"/api/reorder", `{"source_path":"`+filepath.Join(input, "nope.mkv")+`","direction":"up"}`, &status); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("reorder of unknown = %d, want 404", resp.StatusCode)
	}
}

func TestForgetCommand(t *testing.T) {
	ts, q, _, jrnl, input, output, _, _ := newServer(t)
	source := filepath.Join(input, "movie.mkv")
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	final := discovery.FinalOutputPath(output, "movie.mkv")
	// The published output — the end-state Forget banks on.
	if err := os.WriteFile(final, []byte("encoded"), 0o644); err != nil {
		t.Fatal(err)
	}

	var status map[string]string

	// From queued: re-encode by command, then forget the cycle.
	if err := jrnl.Append(journal.Record{
		SourcePath: source, OutputPath: final,
		SourceSize: 5, SourceModTime: time.Now().Add(-time.Hour), // stale fingerprint: forget must re-vouch the current one
		Witnessed: true, DurationMs: 1000,
	}); err != nil {
		t.Fatal(err)
	}
	q.Enqueue(source, filepath.Join(output, ".processing", "movie.m4v"), "movie.mkv", true)
	if resp := postJSON(t, ts.URL+"/api/forget", `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusOK || status["status"] != "forgotten" {
		t.Fatalf("forget queued = %d %v, want 200 forgotten", resp.StatusCode, status)
	}
	if job := q.Dequeue(); job != nil {
		t.Fatalf("the forgotten cycle still dequeues: %+v", job)
	}
	// Durability: the journal now vouches the CURRENT source state,
	// so the skip oracle keeps the job gone across restarts.
	rec, ok := jrnl.Get(final)
	if !ok {
		t.Fatal("forget left the journal without a record for the output")
	}
	info, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	if !rec.Matches(source, info.Size(), info.ModTime()) {
		t.Fatalf("journal still vouches the stale fingerprint: %+v", rec)
	}

	// From parked — the operator's exact flow: re-encode, hold, forget.
	q.Enqueue(source, filepath.Join(output, ".processing", "movie.m4v"), "movie.mkv", true)
	if _, held := q.MarkHeld(source, "held by operator"); !held {
		t.Fatal("setup: MarkHeld refused")
	}
	if err := state.Save(state.SidecarPath(final), &state.FailureRecord{SourcePath: source, Held: true}); err != nil {
		t.Fatal(err)
	}
	if resp := postJSON(t, ts.URL+"/api/forget", `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusOK {
		t.Fatalf("forget held = %d %v, want 200", resp.StatusCode, status)
	}
	if q.IsParked(source) {
		t.Fatal("the forgotten held job stayed parked")
	}
	if _, err := state.Load(state.SidecarPath(final)); !os.IsNotExist(err) {
		t.Error("forget left the held sidecar — a restart would resurrect the job as parked")
	}
	// The current fingerprint is already vouched: no new entry.
	if got := jrnl.Len(); got != 2 {
		t.Errorf("journal Len = %d after an already-vouched forget, want 2 (no downgrade re-append)", got)
	}

	// Scope guards: no published output, nothing queued, running.
	if resp := postJSON(t, ts.URL+"/api/forget", `{"source_path":"`+filepath.Join(input, "fresh.mkv")+`"}`, &status); resp.StatusCode != http.StatusConflict {
		t.Fatalf("forget without an output = %d, want 409 (never-encoded files still need their encode)", resp.StatusCode)
	}
	if resp := postJSON(t, ts.URL+"/api/forget", `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusConflict {
		t.Fatalf("forget with nothing queued = %d, want 409", resp.StatusCode)
	}
	q.Enqueue(source, filepath.Join(output, ".processing", "movie.m4v"), "movie.mkv", false)
	running := q.Dequeue()
	if resp := postJSON(t, ts.URL+"/api/forget", `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusConflict {
		t.Fatalf("forget of a running job = %d, want 409 (Cancel's territory)", resp.StatusCode)
	}
	_ = running
}

// The startup-skip family is parked-class but must never render as a
// parked row (ADR 0009): the frame splits the parked set at the
// display boundary, so the dashboard gets its own blue list and
// count, and the skipped counter stays the oracle's telemetry.
func TestQueueFrameSplitsStartupSkipsFromParked(t *testing.T) {
	ts, q, _, _, input, output, _, _ := newServer(t)

	source := filepath.Join(input, "census.mkv")
	q.RestoreStartupSkipped(source, filepath.Join(output, ".processing", "census.m4v"), "census.mkv", "skipped at startup")
	// A genuinely parked job rides the same map; it must stay a
	// parked row.
	parked := filepath.Join(input, "failed.mkv")
	q.RestoreHeld(parked, filepath.Join(output, ".processing", "failed.m4v"), "failed.mkv", 1, "held by operator")

	var f frame
	getJSON(t, ts.URL+"/api/queue", &f)
	if f.Counts.Parked != 1 || len(f.Parked) != 1 || f.Parked[0].SourcePath != parked {
		t.Fatalf("parked = %+v (count %d), want only the held job", f.Parked, f.Counts.Parked)
	}
	if f.Counts.StartupSkipped != 1 || len(f.StartupSkipped) != 1 {
		t.Fatalf("startup_skipped = %+v (count %d), want the census entry", f.StartupSkipped, f.Counts.StartupSkipped)
	}
	if f.StartupSkipped[0].SourcePath != source || f.StartupSkipped[0].LastError != "skipped at startup" {
		t.Fatalf("startup-skipped view = %+v", f.StartupSkipped[0])
	}

	// Re-arm releases a startup skip like any parked job — the
	// reconsideration lever (ADR 0009), no new command needed.
	var status map[string]string
	if resp := postJSON(t, ts.URL+"/api/rearm", `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusOK {
		t.Fatalf("rearm = %d %v, want 200", resp.StatusCode, status)
	}
	getJSON(t, ts.URL+"/api/queue", &f)
	if f.Counts.StartupSkipped != 0 {
		t.Fatalf("startup_skipped after re-arm = %d, want 0", f.Counts.StartupSkipped)
	}
	if job := q.Dequeue(); job == nil || job.StartupSkip {
		t.Fatalf("re-arm did not requeue the census job cleanly: %+v", job)
	}
}

// newMappedServer wires a Server whose Paths carry OUTPUT_MAPPINGS
// rules (ADR 0010) — the command handlers must derive their sidecar,
// staging, and journal paths through the mapping exactly as the
// planner does.
func newMappedServer(t *testing.T, specs ...config.OutputMappingSpec) (*httptest.Server, *queue.Queue, *journal.Journal, string, string, string) {
	t.Helper()
	input, output := t.TempDir(), t.TempDir()
	processing := filepath.Join(output, ".processing")

	jrnl, err := journal.Open(filepath.Join(output, ".history.jsonl"), 100)
	if err != nil {
		t.Fatalf("journal.Open: %v", err)
	}
	paths := discovery.NewPaths(input, output, processing)
	m, err := discovery.NewOutputMapping(specs, []string{"the"})
	if err != nil {
		t.Fatalf("NewOutputMapping: %v", err)
	}
	paths.SetMapping(m)

	q := queue.NewQueue()
	planner := discovery.New(paths, 3, jrnl, q)
	s := New(Deps{
		Queue:        q,
		Journal:      jrnl,
		Inflight:     inflight.New(),
		Planner:      planner,
		Poller:       poller.New(input, 3, false, nil, nil),
		StabilitySec: 3,
		Paths:        paths,
	})
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, q, jrnl, input, output, processing
}

// The mapping guard (ADR 0010) on the command handlers: a rule that
// maps the source outside the output tree refuses the command before
// any mutation — the queue is untouched, no sidecar is written.
func TestCommandsRefuseUnmappableSource(t *testing.T) {
	ts, q, _, input, output, _ := newMappedServer(t,
		config.OutputMappingSpec{Match: `^(.*)\.mkv`, Replace: `../$1.mkv`},
	)
	source := filepath.Join(input, "movies", "Night.mkv")
	if err := os.MkdirAll(filepath.Dir(source), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	q.Enqueue(source, filepath.Join(output, ".processing", "x.m4v"), "movies/Night.mkv", false)

	var status map[string]string
	for _, cmd := range []string{"hold", "rearm", "forget"} {
		if resp := postJSON(t, ts.URL+"/api/"+cmd, `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusConflict {
			t.Fatalf("%s of an unmappable source = %d %v, want 409", cmd, resp.StatusCode, status)
		}
	}

	// The pending job is untouched: not parked, still in the queue.
	if q.IsParked(source) {
		t.Error("a refused command must not park the job")
	}
	job := q.Dequeue()
	if job == nil || job.SourcePath != source {
		t.Fatalf("the pending job must survive the refusal, got %+v", job)
	}
	// And nothing was written anywhere near the escaped path.
	if _, err := os.Stat(filepath.Join(output, "..", "movies", "Night.m4v.failed")); !os.IsNotExist(err) {
		t.Errorf("a sidecar escaped the output tree: %v", err)
	}
}

// Re-encode and Forget derive their paths through the mapping: the
// fresh cycle stages and publishes at the mapped location, and the
// journaled completion stands at the mapped key.
func TestReencodeAndForgetThroughMapping(t *testing.T) {
	ts, q, jrnl, input, output, processing := newMappedServer(t,
		config.OutputMappingSpec{Match: "^movies/", Replace: "Movies/"},
	)
	source := filepath.Join(input, "movies", "Night.mkv")
	if err := os.MkdirAll(filepath.Dir(source), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	mappedFinal := filepath.Join(output, "Movies", "Night.m4v")

	// A witnessed completion at the mapped key, as the worker writes
	// it after a successful mapped encode.
	if err := os.MkdirAll(filepath.Dir(mappedFinal), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mappedFinal, []byte("encoded"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := jrnl.Append(journal.Record{
		SourcePath: source, OutputPath: mappedFinal, Witnessed: true,
	}); err != nil {
		t.Fatal(err)
	}

	// Re-encode: the fresh cycle carries the mapped staging path.
	var status map[string]string
	if resp := postJSON(t, ts.URL+"/api/reencode", `{"output_path":"`+mappedFinal+`"}`, &status); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("reencode = %d %v, want 202", resp.StatusCode, status)
	}
	job := q.Dequeue()
	if job == nil || job.SourcePath != source {
		t.Fatalf("re-encode did not queue the mapped source: %+v", job)
	}
	if want := filepath.Join(processing, "Movies", "Night.m4v"); job.OutputPath != want {
		t.Errorf("re-encode staging path = %q, want the mapped %q", job.OutputPath, want)
	}

	// Forget from a fresh queued cycle (Forget refuses running jobs —
	// Cancel's territory): the existing output stands as the
	// completion at the mapped key.
	q.MarkDone(source) // the re-encode cycle above finished
	q.Enqueue(source, filepath.Join(processing, "Movies", "Night.m4v"), "movies/Night.mkv", false)
	if resp := postJSON(t, ts.URL+"/api/forget", `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusOK {
		t.Fatalf("forget = %d %v, want 200", resp.StatusCode, status)
	}
	if rec, ok := jrnl.Get(mappedFinal); !ok || rec.OutputPath != mappedFinal {
		t.Errorf("forget's journal vouches %v ok=%v, want the mapped key", rec, ok)
	}
	if q.IsParked(source) {
		t.Error("forget left the job parked")
	}
}

// The commands' durable halves go through the work root (ADR 0011):
// Hold's sidecar lands at the WORK location, and Re-arm clears it
// there — the legacy location next to the output stays clean.
func TestHoldAndRearmThroughWorkRoot(t *testing.T) {
	input, output := t.TempDir(), t.TempDir()
	work := t.TempDir()
	processing := filepath.Join(work, ".processing")

	jrnl, err := journal.Open(filepath.Join(work, ".history.jsonl"), 100)
	if err != nil {
		t.Fatalf("journal.Open: %v", err)
	}
	paths := discovery.NewPaths(input, output, processing)
	paths.SetWorkRoot(work)
	q := queue.NewQueue()
	s := New(Deps{
		Queue:        q,
		Journal:      jrnl,
		Inflight:     inflight.New(),
		Planner:      discovery.New(paths, 3, jrnl, q),
		Poller:       poller.New(input, 3, false, nil, nil),
		StabilitySec: 3,
		Paths:        paths,
	})
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)

	source := filepath.Join(input, "movie.mkv")
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	q.Enqueue(source, filepath.Join(processing, "movie.m4v"), "movie.mkv", false)

	var status map[string]string
	if resp := postJSON(t, ts.URL+"/api/hold", `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusOK {
		t.Fatalf("hold = %d %v, want 200", resp.StatusCode, status)
	}

	workSidecar := filepath.Join(work, "movie.m4v.failed")
	heldRec, err := state.Load(workSidecar)
	if err != nil {
		t.Fatalf("no held sidecar at the work root: %v", err)
	}
	if !heldRec.Held {
		t.Errorf("held sidecar = %+v, want the held flag", heldRec)
	}
	if _, err := os.Stat(filepath.Join(output, "movie.mkv.failed")); !os.IsNotExist(err) {
		t.Errorf("hold wrote next to the output despite the work root: %v", err)
	}

	if resp := postJSON(t, ts.URL+"/api/rearm", `{"source_path":"`+source+`"}`, &status); resp.StatusCode != http.StatusOK {
		t.Fatalf("rearm = %d %v, want 200", resp.StatusCode, status)
	}
	if _, err := os.Stat(workSidecar); !os.IsNotExist(err) {
		t.Errorf("re-arm left the held sidecar at the work root: %v", err)
	}
}

// The v1.5.0 usability surface, pinned structurally (ADR 0015): the
// completions table above the startup skips (issue #57), one header
// filter over every section (issue #56), and every section an
// independently scrolling pane with a sticky heading (issue #55).
// Structure pins only — the #26/#27 lesson stands: curl and served
// HTML cannot prove behavior; the real filtering and scrolling gate
// is the operator's soak.
func TestDashboardPageUsabilitySurface(t *testing.T) {
	ts, _, _, _, _, _, _, _ := newServer(t)
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer resp.Body.Close()
	page, _ := io.ReadAll(resp.Body)
	s := string(page)

	// Issue #57: completions are the live signal; startup skips are
	// steady-state noise — the table comes first.
	completions := strings.Index(s, "Recent completions")
	skipped := strings.Index(s, "Skipped at startup")
	if completions < 0 || skipped < 0 || completions > skipped {
		t.Errorf("section order: completions at %d, startup skips at %d — want the table above the blue list", completions, skipped)
	}

	// Issue #56: one header filter, client-side, base-name matching.
	if !strings.Contains(s, `id="filter"`) || !strings.Contains(s, `placeholder="filter by title…"`) {
		t.Error("the page lost its header filter input (issue #56)")
	}
	// And its honesty rule: reorder buttons disable while a filter
	// hides the true neighbors.
	if !strings.Contains(s, "clear the filter to reorder") {
		t.Error("the page lost the filter-blocked reorder title — order moves on a filtered list would lie about neighbors (issue #56)")
	}
	// Titles only (issue #56 soak feedback): the matcher's shape IS
	// the contract — it sees base(source_path), never the completion
	// date, duration, attempt count, or row notes. Widening it
	// breaks this pin.
	if !strings.Contains(s, "const matches = (p) => !filterText || base(p).toLowerCase().includes(filterText);") {
		t.Error("the title-only matcher changed shape — search must see the file's base name and nothing else (issue #56)")
	}
	// Instant on typing (issue #56 soak feedback): the completions
	// table renders from /api/history, not the SSE frame — the
	// filter must re-render it from the stored response, or the
	// table waits for the 30-second refresh and reads as "some
	// sections don't search."
	if !strings.Contains(s, "if (lastHistory) renderHistory(lastHistory);") {
		t.Error("the filter does not re-render the completions table from the last history response — it would lag up to 30s (issue #56)")
	}

	// Issue #55: every section a bounded scroll pane, headings
	// sticky inside their own scroll box.
	if !strings.Contains(s, "max-height") || !strings.Contains(s, "position: sticky") {
		t.Error("the page lost its section panes — a long list would stretch the page instead of scrolling (issue #55)")
	}
	// Native scrollbars, accepted (issue #55 soak feedback, round 3):
	// the panes scroll with the platform's own bars — overlay on
	// macOS until scrolled, classic where the OS shows them. The
	// drawn-bar experiment is recorded in the commits; what stays
	// pinned is the pane itself.
	if strings.Contains(s, "sbar") {
		t.Error("drawn-scrollbar remnants survived the native fallback (issue #55 round 3)")
	}
}

// ADR 0017's served surface: the history entries carry the
// Selection's reasons and the exact invocation, and entries
// predating the fields serve without them — the modal's
// "not recorded" case.
func TestHistoryServesSelectionAndArgs(t *testing.T) {
	ts, _, _, jrnl, _, output, _, _ := newServer(t)
	if err := jrnl.Append(journal.Record{
		SourcePath: "/in/movie.mkv", OutputPath: output + "/movie.m4v",
		Witnessed: true, DurationMs: 5000,
		Selection: &journal.SelectionRecord{
			AudioTrack:   1,
			AudioLang:    "eng",
			AudioReason:  "English audio track",
			SubtitleMode: "forced", SubtitleTrack: 2,
			EnglishAudio: true,
		},
		CLIArgs: []string{"--audio", "1,1"},
	}); err != nil {
		t.Fatal(err)
	}

	var resp struct {
		Entries []struct {
			Selection *journal.SelectionRecord `json:"selection"`
			CLIArgs   []string                 `json:"cli_args"`
		} `json:"entries"`
	}
	getJSON(t, ts.URL+"/api/history?limit=10", &resp)
	if len(resp.Entries) == 0 {
		t.Fatal("no entries served")
	}
	e := resp.Entries[0]
	if e.Selection == nil || e.Selection.AudioReason != "English audio track" {
		t.Fatalf("selection not served: %+v", e.Selection)
	}
	if len(e.CLIArgs) != 2 || e.CLIArgs[0] != "--audio" {
		t.Fatalf("cli_args not served: %v", e.CLIArgs)
	}

	// The pre-field entry serves without them.
	if err := jrnl.Append(journal.Record{
		SourcePath: "/in/old.mkv", OutputPath: output + "/old.m4v",
		Witnessed: true,
	}); err != nil {
		t.Fatal(err)
	}
	// A fresh response struct, deliberately: decoding into a reused
	// one leaves absent JSON fields at their previous values — the
	// pre-field entry would inherit movie's leftover selection and
	// args, failing an assertion about the SERVER.
	var second struct {
		Entries []struct {
			Selection *journal.SelectionRecord `json:"selection"`
			CLIArgs   []string                 `json:"cli_args"`
		} `json:"entries"`
	}
	getJSON(t, ts.URL+"/api/history?limit=10", &second)
	var legacyFound bool
	for _, e := range second.Entries {
		if e.Selection != nil || e.CLIArgs != nil {
			continue
		}
		legacyFound = true
	}
	if !legacyFound {
		t.Fatal("the pre-field entry was not served without phantom fields")
	}
}

// The Details modal's surface (issue #65, ADR 0017), pinned
// structurally: the modal element, the per-row Details command, its
// delegated case, and the pre-field fallback line. The modal's real
// feel — the pop-up behavior the issue requires — is the operator's
// soak, per the standing #26/#27 acknowledgment.
func TestDashboardDetailsModalSurface(t *testing.T) {
	ts, _, _, _, _, _, _, _ := newServer(t)
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer resp.Body.Close()
	page, _ := io.ReadAll(resp.Body)
	s := string(page)

	if !strings.Contains(s, `id="modal"`) {
		t.Error("the modal element is missing from the page")
	}
	if !strings.Contains(s, `data-cmd="details"`) || !strings.Contains(s, `data-cmd="details-close"`) {
		t.Error("the Details command buttons are missing — Recent completions cannot open the modal")
	}
	if !strings.Contains(s, "case \"details\"") {
		t.Error("the delegated handler lost the details case")
	}
	if !strings.Contains(s, "parameters not recorded (predates this build)") {
		t.Error("the pre-field fallback line is missing — old completions would show a lie instead")
	}
	if !strings.Contains(s, "detailsByOutput") {
		t.Error("the client-side entry map is gone — the modal would have nothing to read")
	}
}

// ADR 0018's plumbing: a re-encode with one-shot overrides enqueues
// a cycle carrying the instruction, and the queue delivers it to
// the worker untouched.
func TestReencodeCarriesOverrides(t *testing.T) {
	ts, q, _, jrnl, input, output, _, _ := newServer(t)
	source := filepath.Join(input, "movie.mkv")
	if err := os.WriteFile(source, []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	final := discovery.FinalOutputPath(output, "movie.mkv")
	if err := os.MkdirAll(filepath.Dir(final), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(final, []byte("out"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := jrnl.Append(journal.Record{SourcePath: source, OutputPath: final, Witnessed: true}); err != nil {
		t.Fatal(err)
	}

	var status map[string]any
	resp := postJSON(t, ts.URL+"/api/reencode",
		`{"output_path":`+fmt.Sprintf("%q", final)+`,"overrides":{"subtitle_mode":"none","audio_track":3}}`, &status)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("reencode = %d %v", resp.StatusCode, status)
	}
	job := q.Dequeue()
	if job == nil {
		t.Fatal("no cycle enqueued")
	}
	if job.Override == nil || job.Override.SubtitleMode != "none" || job.Override.AudioTrack != 3 {
		t.Fatalf("the override did not ride the cycle: %+v", job.Override)
	}
	// As-before carries no override.
	if err := jrnl.Append(journal.Record{SourcePath: source, OutputPath: final, Witnessed: true}); err != nil {
		t.Fatal(err)
	}
	postJSON(t, ts.URL+"/api/reencode", `{"output_path":`+fmt.Sprintf("%q", final)+`}`, &status)
	job2 := q.Dequeue()
	if job2 == nil || job2.Override != nil {
		t.Fatalf("an as-before re-encode must carry no override: %+v", job2)
	}
}
