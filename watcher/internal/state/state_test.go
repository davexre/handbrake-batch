package state

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"syscall"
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

// A sidecar's parent directory may not exist yet: a fresh output tree
// has no mirrored subdirectories until something writes there, and
// the census or the Hold command can be the first writer for a
// nested file. Save owns the parent's existence (the census-marking
// failure that made issue #38's soak encode the whole tree).
func TestSaveCreatesMissingParentDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "The Chosen", "Season 06", "E01.m4v.failed")
	rec := &FailureRecord{SourcePath: "/input/The Chosen/Season 06/E01.mkv", StartupSkipped: true}
	if err := Save(path, rec); err != nil {
		t.Fatalf("Save into a fresh nested tree: %v", err)
	}
	got, err := Load(path)
	if err != nil || !got.StartupSkipped {
		t.Fatalf("round-trip through the created directory: %+v err=%v", got, err)
	}
	// The group-writable contract is a umask-002 statement (main sets
	// it, mirroring hbbatch); only under that umask does a 0o775
	// request survive. Run the check the way the watcher runs.
	prev := syscall.Umask(0o002)
	defer syscall.Umask(prev)
	dir := t.TempDir()
	if err := Save(filepath.Join(dir, "nested", "b.m4v.failed"), rec); err != nil {
		t.Fatalf("Save under the watcher umask: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, "nested"))
	if err != nil {
		t.Fatalf("created directory missing: %v", err)
	}
	if info.Mode().Perm()&0o020 == 0 {
		t.Errorf("created directory is not group-writable (umask-002 contract): mode=%v", info.Mode())
	}
}
