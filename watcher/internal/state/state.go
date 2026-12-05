package state

import (
	"encoding/json"
	"path/filepath"
	"fmt"
	"os"
	"time"
)

// FailureRecord is the contents of a .failed sidecar file. The sidecar
// lives next to the *final* output path (not the transient .processing
// copy — docs/adr/0002), so it survives the atomic publish and is the
// durable record of a job's failure budget across restarts. SourcePath
// makes the record self-describing; the restoring side rediscovers the
// source via the poller, but humans and the dashboard read it here.
type FailureRecord struct {
	SourcePath string `json:"source_path"`
	Attempts   int    `json:"attempts"`
	LastError  string `json:"last_error"`
	LastFailed string `json:"last_failed"` // RFC3339
	// Held marks an operator Hold (ADR 0004): the job stays parked
	// regardless of budget, survives restarts, and blocks re-arm —
	// only an explicit Re-arm clears it, which removes the sidecar
	// entirely. Additive: pre-existing sidecars read as unheld.
	Held bool `json:"held,omitempty"`
	// StartupSkipped marks a Startup skip (ADR 0009): the file was
	// present at the census that ran when SKIP_EXISTING_ON_START
	// first activated, and is durably ignored — restored as skipped
	// at every startup, released by Re-arm or a source change, both
	// of which remove the sidecar. Additive like Held: pre-existing
	// sidecars read as a plain failure record.
	StartupSkipped bool `json:"startup_skipped,omitempty"`
}

// SidecarPath returns the .failed sidecar path for a given output path.
func SidecarPath(outputPath string) string {
	return outputPath + ".failed"
}

// Load reads a .failed sidecar file. Returns os.ErrNotExist if absent.
func Load(path string) (*FailureRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rec FailureRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return &rec, nil
}

// Save writes a .failed sidecar file atomically (write temp, rename).
// The sidecar's parent directory is created first: sidecars live next
// to the *final* output path, and a fresh output tree has no mirrored
// subdirectories until something writes there — the census and the
// Hold command can be the first writers for a nested file, and their
// durability must not depend on an encode having run first (the
// census-marking failure that made issue #38's soak encode the whole
// tree). 0o775 matches the encode path's MkdirAll and the umask-002
// group-writable contract.
func Save(path string, rec *FailureRecord) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o775); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Remove deletes a .failed sidecar file (no error if already absent).
func Remove(path string) error {
	err := os.Remove(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Now returns the current time as RFC3339 (separated out for testing).
var Now = func() time.Time { return time.Now() }
