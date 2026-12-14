// Package journal records completed jobs in an append-only JSONL file at
// <output>/.history.jsonl so the watcher can skip re-encoding files whose
// output exists and whose source is unchanged since the last encode
// (docs/adr/0002-sidecars-and-journal-state-model.md).
//
// Each record carries the source's size+mtime captured at encode time —
// the fingerprint the skip oracle compares against the source on
// discovery. A record is a witnessed completion when this watcher encoded
// the file itself; a pre-journal output discovered later gets an inferred
// completion (witnessed=false), skipped once, and upgraded to witnessed on
// its next encode.
//
// The journal is append-only on the hot path (completions are pure
// appends); a cap prune rewrites the file atomically, keeping the newest
// entries. A torn final line (crash mid-append) is tolerated on load.
package journal

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"os"
	"strings"
	"sync"
	"time"
)

// DefaultMaxEntries bounds the journal when no explicit cap is given.
const DefaultMaxEntries = 10000

// Record is one completed job in the journal. The fingerprint
// (SourcePath, SourceSize, SourceModTime) is captured at encode time.
// SelectionRecord is the encode's business logic as recorded per
// completion (ADR 0017): the chosen audio track with the reason it
// won, and the subtitle behavior. The journal owns the type — the
// durable store keeps no dependency on the policy package — and
// runJob maps the Selection's own Decision into it at success.
// Additive fields: entries predating them read as absent, which
// the dashboard shows as "not recorded", never as wrong.
type SelectionRecord struct {
	AudioTrack    int    `json:"audio_track"`
	AudioLang     string `json:"audio_lang,omitempty"`
	AudioReason   string `json:"audio_reason,omitempty"`
	AudioDetail   string `json:"audio_detail,omitempty"`
	SubtitleMode  string `json:"subtitle_mode,omitempty"` // forced, english, or scan
	SubtitleTrack int    `json:"subtitle_track,omitempty"`
	SubtitleLang  string `json:"subtitle_lang,omitempty"`
	SubtitleTitle string `json:"subtitle_title,omitempty"`
	EnglishAudio  bool   `json:"english_audio"`
}

type Record struct {
	SourcePath    string    `json:"source_path"`
	OutputPath    string    `json:"output_path"`
	SourceSize    int64     `json:"source_size"`
	SourceModTime time.Time `json:"source_mtime"`
	CompletedAt   time.Time `json:"completed_at"`
	Witnessed     bool      `json:"witnessed"`
	// DurationMs is the job's encode duration in milliseconds, stamped
	// at completion (dashboard metrics, ADR 0003). Additive field:
	// pre-existing and inferred entries read as zero, which the
	// dashboard shows as unknown rather than wrong.
	DurationMs int64 `json:"duration_ms,omitempty"`
	// Selection is the business logic the encode ran under (ADR
	// 0017): the why of each track pick. Additive — absent on
	// entries predating the field.
	Selection *SelectionRecord `json:"selection,omitempty"`
	// CLIArgs is the exact HandBrakeCLI argument vector the encode
	// ran with (ADR 0017) — the parameters, re-runnable by hand.
	// Additive, same as Selection.
	CLIArgs []string `json:"cli_args,omitempty"`
}

// Matches reports whether a source file is unchanged since this record's
// encode: same path, size, and mtime.
func (r Record) Matches(sourcePath string, size int64, modTime time.Time) bool {
	return r.SourcePath == sourcePath &&
		r.SourceSize == size &&
		r.SourceModTime.Equal(modTime)
}

// Journal is a thread-safe append-only completion journal with an
// in-memory index for skip lookups. The zero value is not usable; call
// Open.
type Journal struct {
	mu         sync.Mutex
	path       string
	maxEntries int
	records    []Record          // in append order (oldest first)
	byOutput   map[string]Record // newest record per output path
}

// Open loads the journal at path, creating nothing if it is absent. A
// cap of <= 0 falls back to DefaultMaxEntries. Unparseable lines are
// skipped with a warning — a torn final line from a crash mid-append
// must not prevent startup.
func Open(path string, maxEntries int) (*Journal, error) {
	if maxEntries <= 0 {
		maxEntries = DefaultMaxEntries
	}
	j := &Journal{
		path:       path,
		maxEntries: maxEntries,
		byOutput:   make(map[string]Record),
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return j, nil
		}
		return nil, err
	}

	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec Record
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			log.Printf("journal: skipping unparseable line %d in %s: %v", i+1, path, err)
			continue
		}
		j.records = append(j.records, rec)
		j.byOutput[rec.OutputPath] = rec
	}

	// Honor a shrunken cap immediately rather than waiting for the next
	// append to trigger the prune.
	if len(j.records) > j.maxEntries {
		if err := j.pruneLocked(); err != nil {
			log.Printf("journal: prune at load failed (will retry on next append): %v", err)
		}
	}
	return j, nil
}

// Append writes rec as one JSONL line and indexes it. CompletedAt is
// stamped with the current time when zero. When the journal exceeds its
// cap, it is pruned to the newest maxEntries records via an atomic
// rewrite (write temp, rename), mirroring the sidecar write contract.
func (j *Journal) Append(rec Record) error {
	if rec.CompletedAt.IsZero() {
		rec.CompletedAt = time.Now()
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	line = append(line, '\n')

	j.mu.Lock()
	defer j.mu.Unlock()

	f, err := os.OpenFile(j.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(line); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	j.records = append(j.records, rec)
	j.byOutput[rec.OutputPath] = rec

	if len(j.records) > j.maxEntries {
		return j.pruneLocked()
	}
	return nil
}

// Get returns the newest record for an output path.
func (j *Journal) Get(outputPath string) (Record, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	rec, ok := j.byOutput[outputPath]
	return rec, ok
}

// Len returns the number of records currently retained.
func (j *Journal) Len() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.records)
}

// Recent returns up to n records, newest first — the dashboard's
// completion history (ADR 0003). Records are kept in append order
// (oldest first), so newest-first is a bounded reverse walk.
func (j *Journal) Recent(n int) []Record {
	j.mu.Lock()
	defer j.mu.Unlock()
	if n <= 0 || len(j.records) == 0 {
		return nil
	}
	if n > len(j.records) {
		n = len(j.records)
	}
	out := make([]Record, n)
	for i := 0; i < n; i++ {
		out[i] = j.records[len(j.records)-1-i]
	}
	return out
}

// pruneLocked rewrites the journal keeping only the newest maxEntries
// records. Callers hold j.mu.
func (j *Journal) pruneLocked() error {
	kept := j.records[len(j.records)-j.maxEntries:]

	var buf bytes.Buffer
	for _, rec := range kept {
		line, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}

	tmp := j.path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, j.path); err != nil {
		return err
	}

	// Fresh copy: the subslice shares its backing array with the old
	// slice, and later appends would write into stale record slots.
	j.records = append([]Record(nil), kept...)

	// Rebuild the index: a pruned record may have been the newest for its
	// output path (duplicate completions of the same file beyond the cap).
	j.byOutput = make(map[string]Record, len(j.records))
	for _, rec := range j.records {
		j.byOutput[rec.OutputPath] = rec
	}
	return nil
}
