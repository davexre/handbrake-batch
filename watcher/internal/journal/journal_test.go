package journal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// openTest opens a journal over a fresh temp dir with a small cap.
func openTest(t *testing.T, maxEntries int) *Journal {
	t.Helper()
	j, err := Open(filepath.Join(t.TempDir(), ".history.jsonl"), maxEntries)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return j
}

// rec builds a distinct record for output path "out-<n>.m4v".
func rec(n int, size int64) Record {
	return Record{
		SourcePath:    "/input/movie" + strconv.Itoa(n) + ".mkv",
		OutputPath:    "/output/movie" + strconv.Itoa(n) + ".m4v",
		SourceSize:    size,
		SourceModTime: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		Witnessed:     true,
	}
}

func TestAppendRoundTripsThroughReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".history.jsonl")
	j, err := Open(path, 100)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	want := rec(1, 42)
	want.CompletedAt = time.Date(2026, 12, 1, 11, 30, 0, 0, time.UTC)
	if err := j.Append(want); err != nil {
		t.Fatalf("Append: %v", err)
	}

	// A fresh instance must see the record exactly as written.
	j2, err := Open(path, 100)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got, ok := j2.Get("/output/movie1.m4v")
	if !ok {
		t.Fatal("record missing after reopen")
	}
	if got.SourcePath != want.SourcePath || got.SourceSize != want.SourceSize {
		t.Errorf("roundtrip mismatch: got %+v want %+v", got, want)
	}
	if !got.SourceModTime.Equal(want.SourceModTime) || !got.CompletedAt.Equal(want.CompletedAt) {
		t.Errorf("timestamp precision lost: got mtime=%v completed=%v", got.SourceModTime, got.CompletedAt)
	}
	if !got.Witnessed {
		t.Errorf("Witnessed lost in roundtrip: %+v", got)
	}

	// Matches must hold for the recorded fingerprint and fail for any
	// change to path, size, or mtime.
	if !got.Matches(want.SourcePath, want.SourceSize, want.SourceModTime) {
		t.Error("Matches rejected its own recorded fingerprint")
	}
	if got.Matches(want.SourcePath, want.SourceSize+1, want.SourceModTime) {
		t.Error("Matches accepted a changed size")
	}
	if got.Matches("/input/other.mkv", want.SourceSize, want.SourceModTime) {
		t.Error("Matches accepted a different source path")
	}
	changed := want.SourceModTime.Add(time.Second)
	if got.Matches(want.SourcePath, want.SourceSize, changed) {
		t.Error("Matches accepted a changed mtime")
	}
}

func TestAppendStampsCompletedAt(t *testing.T) {
	j := openTest(t, 100)
	before := time.Now()
	if err := j.Append(rec(2, 1)); err != nil {
		t.Fatalf("Append: %v", err)
	}
	got, _ := j.Get("/output/movie2.m4v")
	if got.CompletedAt.Before(before) {
		t.Errorf("CompletedAt = %v, want auto-stamped at/after %v", got.CompletedAt, before)
	}
}

func TestDurationRoundTripsThroughReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".history.jsonl")
	j, err := Open(path, 100)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	withDuration := rec(7, 1)
	withDuration.DurationMs = 251_000
	if err := j.Append(withDuration); err != nil {
		t.Fatalf("Append: %v", err)
	}
	// A zero-duration record (inferred completion) stays byte-identical
	// to the pre-ADR-0003 format — duration_ms is omitted entirely.
	if err := j.Append(rec(8, 1)); err != nil {
		t.Fatalf("Append: %v", err)
	}

	j2, err := Open(path, 100)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got, ok := j2.Get("/output/movie7.m4v")
	if !ok || got.DurationMs != 251_000 {
		t.Fatalf("DurationMs = %d ok=%v after reopen, want 251000", got.DurationMs, ok)
	}

	// A pre-ADR-0003 journal line (no duration_ms key) reads as zero —
	// unknown, not wrong; no migration (ADR 0003).
	legacy := `{"source_path":"/input/movie9.mkv","output_path":"/output/movie9.m4v","source_size":1,"source_mtime":"2026-12-01T10:00:00Z","completed_at":"2026-12-01T10:05:00Z","witnessed":true}`
	if err := os.WriteFile(path, []byte(legacy+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	j3, err := Open(path, 100)
	if err != nil {
		t.Fatalf("reopen legacy: %v", err)
	}
	got3, ok := j3.Get("/output/movie9.m4v")
	if !ok || got3.DurationMs != 0 {
		t.Fatalf("legacy DurationMs = %d ok=%v, want zero without error", got3.DurationMs, ok)
	}
}

func TestRecentReturnsNewestFirst(t *testing.T) {
	j := openTest(t, 100)
	for i := 1; i <= 5; i++ {
		if err := j.Append(rec(i, int64(i))); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
	}

	recent := j.Recent(3)
	if len(recent) != 3 {
		t.Fatalf("Recent(3) len = %d, want 3", len(recent))
	}
	wantOrder := []string{"/output/movie5.m4v", "/output/movie4.m4v", "/output/movie3.m4v"}
	for i, want := range wantOrder {
		if recent[i].OutputPath != want {
			t.Errorf("Recent(3)[%d] = %q, want %q", i, recent[i].OutputPath, want)
		}
	}

	if got := j.Recent(100); len(got) != 5 {
		t.Errorf("Recent(100) len = %d, want all 5", len(got))
	}
	if got := j.Recent(0); got != nil {
		t.Errorf("Recent(0) = %v, want nil", got)
	}
}

func TestNewestRecordPerOutputWins(t *testing.T) {
	j := openTest(t, 100)

	first := rec(3, 100)
	second := rec(3, 200) // same output, re-encoded source
	if err := j.Append(first); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := j.Append(second); err != nil {
		t.Fatalf("Append: %v", err)
	}

	got, ok := j.Get("/output/movie3.m4v")
	if !ok || got.SourceSize != 200 {
		t.Fatalf("Get returned %+v, ok=%v; want the newest (size 200) record", got, ok)
	}
	if j.Len() != 2 {
		t.Errorf("Len = %d, want both records retained (index is last-wins, not replace)", j.Len())
	}
}

func TestPruneDropsOldestBeyondCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".history.jsonl")
	j, err := Open(path, 5)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for i := 1; i <= 8; i++ {
		if err := j.Append(rec(i, int64(i))); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
	}

	if j.Len() != 5 {
		t.Fatalf("Len = %d after prune, want 5", j.Len())
	}
	if _, ok := j.Get("/output/movie1.m4v"); ok {
		t.Error("oldest record survived the prune")
	}
	if _, ok := j.Get("/output/movie3.m4v"); ok {
		t.Error("record 3 (beyond cap) survived the prune")
	}
	if _, ok := j.Get("/output/movie8.m4v"); !ok {
		t.Error("newest record dropped by the prune")
	}

	// The pruned file on disk must match the retained set exactly.
	j2, err := Open(path, 5)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if j2.Len() != 5 {
		t.Errorf("reopen Len = %d, want 5", j2.Len())
	}
	if _, ok := j2.Get("/output/movie8.m4v"); !ok {
		t.Error("prune was not durable across reopen")
	}

	// Appending after a prune continues without resurrecting dropped
	// records (the slice copy must not alias stale slots).
	if err := j.Append(rec(9, 9)); err != nil {
		t.Fatalf("Append after prune: %v", err)
	}
	if j.Len() != 5 {
		t.Errorf("Len = %d after post-prune append, want 5", j.Len())
	}
	if _, ok := j.Get("/output/movie4.m4v"); ok {
		t.Error("append after prune resurrected a dropped record")
	}
}

func TestOpenPrunesOverCapFileImmediately(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".history.jsonl")
	var lines []byte
	for i := 1; i <= 7; i++ {
		line, _ := json.Marshal(rec(i, int64(i)))
		lines = append(lines, line...)
		lines = append(lines, '\n')
	}
	if err := os.WriteFile(path, lines, 0o644); err != nil {
		t.Fatal(err)
	}

	j, err := Open(path, 5)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if j.Len() != 5 {
		t.Errorf("Len = %d at load, want immediate prune to 5", j.Len())
	}
	if _, ok := j.Get("/output/movie1.m4v"); ok {
		t.Error("oldest record survived load-time prune")
	}
}

func TestOpenToleratesTornTailAndGarbage(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".history.jsonl")
	good, _ := json.Marshal(rec(5, 55))
	// A valid line, then a torn partial line (crash mid-append, no
	// trailing newline), then a trailing newline from the next append
	// start. Load must keep the good record and not fail.
	content := append([]byte(nil), good...)
	content = append(content, '\n')
	content = append(content, `{"source_path": "movie.mkv", "output_pa`...)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}

	j, err := Open(path, 100)
	if err != nil {
		t.Fatalf("Open with torn tail: %v", err)
	}
	if j.Len() != 1 {
		t.Fatalf("Len = %d, want 1 good record", j.Len())
	}
	if _, ok := j.Get("/output/movie5.m4v"); !ok {
		t.Error("good record lost alongside the torn tail")
	}

	// And the journal must remain appendable after loading a torn tail.
	if err := j.Append(rec(6, 66)); err != nil {
		t.Fatalf("Append after torn-tail load: %v", err)
	}
	if j.Len() != 2 {
		t.Errorf("Len = %d after append, want 2", j.Len())
	}
}

func TestConcurrentAppendsSerialize(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".history.jsonl")
	j, err := Open(path, 10000)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	const workers, each = 8, 50
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				n := w*each + i + 1
				if err := j.Append(rec(n, int64(n))); err != nil {
					t.Errorf("Append %d: %v", n, err)
				}
			}
		}(w)
	}
	wg.Wait()

	// Every record must be present and whole; interleaved partial writes
	// would surface as parse failures on reopen.
	j2, err := Open(path, 10000)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if j2.Len() != workers*each {
		t.Fatalf("reopen Len = %d, want %d", j2.Len(), workers*each)
	}
	for n := 1; n <= workers*each; n++ {
		if _, ok := j2.Get("/output/movie" + strconv.Itoa(n) + ".m4v"); !ok {
			t.Errorf("record %d missing after concurrent appends", n)
		}
	}
}

func TestOpenAbsentFileIsEmpty(t *testing.T) {
	j, err := Open(filepath.Join(t.TempDir(), "missing.jsonl"), 100)
	if err != nil {
		t.Fatalf("Open absent: %v", err)
	}
	if j.Len() != 0 {
		t.Errorf("Len = %d for absent journal, want 0", j.Len())
	}
}

// ADR 0017's additive fields round-trip: the Selection with its
// reasons and the exact CLI invocation persist per completion, and
// pre-field lines parse unchanged — the torn-tail and legacy
// guarantees the journal always carried.
func TestSelectionAndCLIArgsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".history.jsonl")
	j, err := Open(path, 100)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	want := &SelectionRecord{
		AudioTrack:    2,
		AudioLang:     "eng",
		AudioReason:   "English audio track",
		SubtitleMode:  "scan",
		SubtitleTrack: 0,
		EnglishAudio:  true,
	}
	if err := j.Append(Record{
		SourcePath: "/in/x.mkv", OutputPath: "/out/x.m4v",
		Witnessed: true,
		Selection: want,
		CLIArgs:   []string{"--audio", "2,2", "--aencoder", "copy"},
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}

	j2, err := Open(path, 100)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got, ok := j2.Get("/out/x.m4v")
	if !ok {
		t.Fatal("entry missing after reopen")
	}
	if got.Selection == nil || got.Selection.AudioReason != want.AudioReason || got.Selection.SubtitleMode != "scan" {
		t.Fatalf("selection did not round-trip: %+v", got.Selection)
	}
	if len(got.CLIArgs) != 4 || got.CLIArgs[1] != "2,2" {
		t.Fatalf("cli_args did not round-trip: %v", got.CLIArgs)
	}

	// Legacy lines parse without the fields.
	if err := os.WriteFile(path, []byte(`{"source_path":"/in/old.mkv","output_path":"/out/old.m4v","witnessed":true}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	j3, err := Open(path, 100)
	if err != nil {
		t.Fatalf("legacy reopen: %v", err)
	}
	legacy, ok := j3.Get("/out/old.m4v")
	if !ok || legacy.Selection != nil || legacy.CLIArgs != nil {
		t.Fatalf("legacy entry gained phantom fields: %+v", legacy)
	}
}
