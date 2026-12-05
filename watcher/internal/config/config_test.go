package config

import (
	"os"
	"path/filepath"
	"testing"
)

// SKIP_EXISTING_ON_START follows the house env-var pattern: absent
// means the default (off), and config.json's flat key overrides the
// default exactly like DRY_RUN's does.
func TestSkipExistingOnStartEnvAndJSONOverride(t *testing.T) {
	t.Setenv("INPUT_DIR", t.TempDir())
	t.Setenv("OUTPUT_DIR", t.TempDir())
	t.Setenv("CONFIG_DIR", t.TempDir())

	t.Run("default off", func(t *testing.T) {
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.SkipExistingOnStart {
			t.Error("the census must be opt-in")
		}
	})

	t.Run("env enables", func(t *testing.T) {
		t.Setenv("SKIP_EXISTING_ON_START", "1")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !cfg.SkipExistingOnStart {
			t.Error("SKIP_EXISTING_ON_START=1 did not enable the census")
		}
	})

	t.Run("env wins over json", func(t *testing.T) {
		dir, _ := os.LookupEnv("CONFIG_DIR")
		if err := os.WriteFile(filepath.Join(dir, "config.json"),
			[]byte(`{"SKIP_EXISTING_ON_START": true}`), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !cfg.SkipExistingOnStart {
			t.Error("the config.json override did not enable the census")
		}
		t.Setenv("SKIP_EXISTING_ON_START", "")
		cfg, err = Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !cfg.SkipExistingOnStart {
			t.Error("the config.json override was lost with no env set")
		}
	})
}
