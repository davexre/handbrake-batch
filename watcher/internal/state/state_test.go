package state

import (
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
