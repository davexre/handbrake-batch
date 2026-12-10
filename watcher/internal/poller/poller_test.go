package poller

import (
	"os"
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestFirstObservationAdoptsFileMtime(t *testing.T) {
	input := t.TempDir()
	oldFile := filepath.Join(input, "completed.mkv")
	freshFile := filepath.Join(input, "arriving.mkv")
	for _, f := range []string{oldFile, freshFile} {
		if err := os.WriteFile(f, []byte("media"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A file that has been sitting unchanged for an hour: its mtime IS
	// its stability record (issue #25) — first observation must not
	// impose a fresh window on it.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(oldFile, old, old); err != nil {
		t.Fatal(err)
	}

	p := New(input, 60, false, nil, nil)
	if err := p.ScanExisting(nil, nil); err != nil {
		t.Fatalf("ScanExisting: %v", err)
	}

	awaiting := p.Awaiting()
	if _, ok := awaiting[oldFile]; ok {
		t.Error("a long-unchanged file showed as awaiting stability; its own mtime already settled the window")
	}
	if _, ok := awaiting[freshFile]; !ok {
		t.Error("a just-arrived file is not awaiting stability; it needs its window")
	}

	// The old file is immediately eligible: the first flush reports it,
	// so the startup scan never delays work behind a phantom window.
	var reported []string
	p.flushStable(func(path string) { reported = append(reported, path) })
	sawOld, sawFresh := false, false
	for _, path := range reported {
		if path == oldFile {
			sawOld = true
		}
		if path == freshFile {
			sawFresh = true
		}
	}
	if !sawOld {
		t.Error("the immediately-eligible file was not reported on the first flush")
	}
	if sawFresh {
		t.Error("the fresh file was reported before its window elapsed")
	}
}

func TestAwaitingListsOnlyEntriesInsideTheirWindow(t *testing.T) {
	p := New(t.TempDir(), 1, false, nil, nil)
	now := time.Now()
	stale := "/in/stale.mkv"
	fresh := "/in/fresh.mkv"
	p.track(stale, 1, now.Add(-time.Minute))
	p.track(fresh, 1, now.Add(-100*time.Millisecond))

	awaiting := p.Awaiting()
	if _, ok := awaiting[stale]; ok {
		t.Error("an entry whose window already elapsed still listed as awaiting — it is already eligible, not stable-pending")
	}
	if _, ok := awaiting[fresh]; !ok {
		t.Error("an entry inside its window is missing from awaiting")
	}

	// Enqueued entries never show, window or not.
	p.mu.Lock()
	p.pending[fresh].enqueued = true
	p.mu.Unlock()
	if _, ok := p.Awaiting()[fresh]; ok {
		t.Error("an enqueued entry showed as awaiting")
	}
}

func TestZeroOrFutureMtimeFallsBackToNow(t *testing.T) {
	p := New(t.TempDir(), 60, false, nil, nil)
	for _, path := range []string{"/in/zero.mkv", "/in/future.mkv"} {
		before := time.Now()
		mtime := time.Time{}
		if path == "/in/future.mkv" {
			mtime = before.Add(time.Hour)
		}
		p.track(path, 1, mtime)
		p.mu.Lock()
		stableAt := p.pending[path].stableAt
		p.mu.Unlock()
		if stableAt.Before(before) {
			t.Errorf("%s: stableAt = %v, want clamped to now (broken metadata must not open a time machine)", path, stableAt)
		}
	}
}

func TestLiveChangeRestartsClockAtNow(t *testing.T) {
	// A change observed live restarts the clock at the observation —
	// the existing behavior the mtime adoption must not disturb.
	p := New(t.TempDir(), 60, false, nil, nil)
	source := "/in/growing.mkv"
	old := time.Now().Add(-time.Hour)
	p.track(source, 1, old)
	p.track(source, 2, old.Add(time.Minute)) // different size: a change

	p.mu.Lock()
	stableAt := p.pending[source].stableAt
	p.mu.Unlock()
	if stableAt.Before(old.Add(time.Minute)) {
		t.Errorf("a live change did not restart the stability clock: %v", stableAt)
	}
	if _, ok := p.Awaiting()[source]; !ok {
		t.Error("a freshly changed file is not awaiting stability")
	}
}

// The startup census seam (ADR 0009): ScanExisting's onStartup hook
// receives every media file the walk finds, synchronously and in walk
// order, and only media — the census never sees ignored files. The
// poller itself stays policy-free: it reports paths, nothing else.
func TestScanExistingStartupHookSeesMediaFiles(t *testing.T) {
	input := t.TempDir()
	media := filepath.Join(input, "movie.mkv")
	ignored := filepath.Join(input, "notes.txt")
	for _, f := range []string{media, ignored} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	p := New(input, 60, false, nil, nil)
	var seen []string
	if err := p.ScanExisting(nil, func(path string) { seen = append(seen, path) }); err != nil {
		t.Fatalf("ScanExisting: %v", err)
	}
	if len(seen) != 1 || seen[0] != media {
		t.Fatalf("startup hook saw %q, want exactly the media file", seen)
	}

	// The nil sink behaves exactly as before: a plain walk.
	if err := p.ScanExisting(nil, nil); err != nil {
		t.Fatalf("ScanExisting with no startup sink: %v", err)
	}
}

// Run's onStartupDone fires once the initial walk has finished — the
// caller's cue to write the census marker — and never on later
// restarts of the loop (the ctx is cancelled immediately after).
func TestRunFiresStartupDoneAfterInitialScan(t *testing.T) {
	input := t.TempDir()
	media := filepath.Join(input, "movie.mkv")
	if err := os.WriteFile(media, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := New(input, 60, false, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{}, 1)
	go func() {
		_ = p.Run(ctx, nil, func(string) {}, func() { done <- struct{}{} }, 50*time.Millisecond)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the startup-done callback never fired after the initial scan")
	}
	cancel()
}
