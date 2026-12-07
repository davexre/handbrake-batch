package config

import (
	"os"
	"path/filepath"
	"strings"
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

// OUTPUT_MAPPINGS is config.json's first structured key (ADR 0010): a
// list, so it has no env form, and a malformed list is a hard error —
// the rules decide where files get written, so half-read rules are
// worse than none (the flat keys skip malformed values silently,
// matching their env-var fallbacks; a list has no fallback).
func TestOutputMappingsFromConfigJSON(t *testing.T) {
	t.Setenv("INPUT_DIR", t.TempDir())
	t.Setenv("OUTPUT_DIR", t.TempDir())
	t.Setenv("CONFIG_DIR", t.TempDir())
	dir, _ := os.LookupEnv("CONFIG_DIR")

	t.Run("absent means no mapping", func(t *testing.T) {
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.OutputMappings != nil {
			t.Errorf("want no rules by default, got %+v", cfg.OutputMappings)
		}
	})

	t.Run("parses in order", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "config.json"),
			[]byte(`{"OUTPUT_MAPPINGS": [{"match": "^movies/", "replace": "Movies/"}, {"match": "^tv/", "replace": "TV Shows/"}]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		want := []OutputMappingSpec{
			{Match: "^movies/", Replace: "Movies/"},
			{Match: "^tv/", Replace: "TV Shows/"},
		}
		if len(cfg.OutputMappings) != len(want) {
			t.Fatalf("want %d rules, got %+v", len(want), cfg.OutputMappings)
		}
		for i, spec := range cfg.OutputMappings {
			if spec != want[i] {
				t.Errorf("rule %d = %+v, want %+v (order is the precedence)", i+1, spec, want[i])
			}
		}
	})

	t.Run("empty list means no mapping", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "config.json"),
			[]byte(`{"OUTPUT_MAPPINGS": []}`), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if len(cfg.OutputMappings) != 0 {
			t.Errorf("an empty list must map nothing, got %+v", cfg.OutputMappings)
		}
	})

	t.Run("malformed list is a hard error", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "config.json"),
			[]byte(`{"OUTPUT_MAPPINGS": "^movies/"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(); err == nil {
			t.Fatal("a scalar where the rule list belongs must fail Load, not pass silently")
		}
	})

	t.Run("empty match is refused with the rule number", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "config.json"),
			[]byte(`{"OUTPUT_MAPPINGS": [{"match": "^tv/", "replace": "TV Shows/"}, {"match": "", "replace": "x"}]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Load()
		if err == nil {
			t.Fatal("an empty match must fail Load")
		}
		if !strings.Contains(err.Error(), "rule 2") {
			t.Errorf("the error must name rule 2, got: %v", err)
		}
	})
}

// WORK_DIR follows the house env-var pattern (ADR 0011): unset means
// the output tree — the pre-option layout — and the default follows
// wherever OUTPUT_DIR ends up, env or json.
func TestWorkDirEnvAndJSONOverride(t *testing.T) {
	out := t.TempDir()
	t.Setenv("INPUT_DIR", t.TempDir())
	t.Setenv("OUTPUT_DIR", out)
	t.Setenv("CONFIG_DIR", t.TempDir())
	dir, _ := os.LookupEnv("CONFIG_DIR")

	t.Run("unset defaults to the output tree", func(t *testing.T) {
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.WorkDir != out {
			t.Errorf("WorkDir = %q, want the output dir %q", cfg.WorkDir, out)
		}
	})

	t.Run("json sets a separate work root", func(t *testing.T) {
		work := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config.json"),
			[]byte(`{"WORK_DIR": "`+work+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.WorkDir != work {
			t.Errorf("WorkDir = %q, want the json value %q", cfg.WorkDir, work)
		}
	})

	t.Run("the default follows a json OUTPUT_DIR", func(t *testing.T) {
		t.Setenv("OUTPUT_DIR", "") // let the json value win
		out2 := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config.json"),
			[]byte(`{"OUTPUT_DIR": "`+out2+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.WorkDir != out2 {
			t.Errorf("WorkDir = %q, want to follow OUTPUT_DIR to %q", cfg.WorkDir, out2)
		}
	})

	t.Run("env beats json", func(t *testing.T) {
		work := t.TempDir()
		t.Setenv("WORK_DIR", work)
		if err := os.WriteFile(filepath.Join(dir, "config.json"),
			[]byte(`{"WORK_DIR": "/nowhere"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.WorkDir != work {
			t.Errorf("WorkDir = %q, want the env value %q", cfg.WorkDir, work)
		}
	})
}
