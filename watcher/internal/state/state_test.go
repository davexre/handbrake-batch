package state

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSidecarPath(t *testing.T) {
	if got, want := SidecarPath("/output/movie.m4v"), "/output/movie.m4v.failed"; got != want {
		t.Errorf("SidecarPath = %q, want %q", got, want)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "movie.m4v.failed")
	want := &FailureRecord{
		SourcePath: "/input/movie.mkv",
		Attempts:   3,
		LastError:  "fail: /input/movie.mkv — exit code 3 | ERROR: could not read",
		LastFailed: "2026-12-01T10:30:00Z",
	}
	if err := Save(path, want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if *got != *want {
		t.Errorf("roundtrip mismatch:\n got:  %+v\n want: %+v", *got, *want)
	}

	// The write must be atomic: no .tmp leftover next to the sidecar.
	if _, err := os.Stat(path + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temp file left behind: %v", err)
	}
}

func TestLoadAbsentReturnsErrNotExist(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "nope.failed"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Load absent = %v, want os.ErrNotExist", err)
	}
}

func TestLoadCorruptSidecarErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "corrupt.failed")
	if err := os.WriteFile(path, []byte(`{"attempts": `), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("Load accepted a corrupt sidecar; the caller must distinguish this from absent")
	}
}

func TestRemoveIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "movie.m4v.failed")
	if err := Save(path, &FailureRecord{Attempts: 1}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := Remove(path); err != nil {
		t.Fatalf("Remove existing: %v", err)
	}
	if err := Remove(path); err != nil {
		t.Errorf("Remove absent = %v, want nil (no error if already absent)", err)
	}
}

func TestNowIsReplaceable(t *testing.T) {
	orig := Now
	defer func() { Now = orig }()
	fake := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	Now = func() time.Time { return fake }
	if !Now().Equal(fake) {
		t.Error("Now override did not take effect")
	}
}

func TestHeldRoundTripsAndOmitsWhenFalse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "movie.m4v.failed")
	rec := &FailureRecord{
		SourcePath: "/input/movie.mkv",
		Attempts:   0,
		LastError:  "held by operator",
		LastFailed: "2026-12-01T12:00:00Z",
		Held:       true,
	}
	if err := Save(path, rec); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !got.Held {
		t.Error("held flag did not round-trip — the restart restore rule depends on it")
	}

	// A held sidecar with an unspent budget is the point: 0 attempts,
	// held — restore-as-parked must win over the unspent-budget rule.
	// And a plain (non-held) record stays byte-identical to the
	// pre-ADR-0004 format: no held key at all.
	plain := filepath.Join(t.TempDir(), "plain.m4v.failed")
	if err := Save(plain, &FailureRecord{Attempts: 1, LastError: "boom"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("held")) {
		t.Errorf("non-held sidecar gained a held key: %s", data)
	}

	// A pre-ADR-0004 sidecar (no held key) reads as unheld, no
	// migration.
	legacy := filepath.Join(t.TempDir(), "legacy.m4v.failed")
	if err := os.WriteFile(legacy, []byte(`{"attempts":2,"last_error":"boom"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	gotLegacy, err := Load(legacy)
	if err != nil {
		t.Fatalf("Load legacy: %v", err)
	}
	if gotLegacy.Held {
		t.Error("legacy sidecar read as held")
	}
}

// A startup-skip sidecar round-trips its flag, and a plain record
// stays byte-identical to the pre-ADR-0009 format — the same additive
// discipline Held followed (ADR 0004).
func TestStartupSkippedRoundTripsAndOmitsWhenFalse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "movie.m4v.failed")
	rec := &FailureRecord{
		SourcePath:     "/input/movie.mkv",
		StartupSkipped: true,
		LastFailed:     "2026-12-05T12:00:00Z",
	}
	if err := Save(path, rec); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !got.StartupSkipped {
		t.Error("startup_skipped flag did not round-trip — the restore rule depends on it")
	}

	plain := filepath.Join(t.TempDir(), "plain.m4v.failed")
	if err := Save(plain, &FailureRecord{Attempts: 1, LastError: "boom"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("startup_skipped")) {
		t.Errorf("non-skipped sidecar gained a startup key: %s", data)
	}
}
