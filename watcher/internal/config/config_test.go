package config

import (
	"encoding/json"
	"fmt"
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

// The deprecation surface (ADR 0013, extended by ADR 0014): every
// moved knob set in the environment is flagged — honored this
// release, named at startup, removed in v2.0. The path knobs have
// their own test; WORK_DIR is deliberately not on any list: env is
// its permanent home (compose interpolates it for the healthcheck).
func TestDeprecatedEnvListsMovedKnobs(t *testing.T) {
	t.Run("nothing set, nothing deprecated", func(t *testing.T) {
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if len(cfg.DeprecatedEnv) != 0 {
			t.Errorf("DeprecatedEnv = %v, want empty", cfg.DeprecatedEnv)
		}
	})

	t.Run("a moved knob set in the environment is named", func(t *testing.T) {
		t.Setenv("MAX_ATTEMPTS", "10")
		t.Setenv("STABILITY_SECONDS", "30")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if len(cfg.DeprecatedEnv) != 2 {
			t.Fatalf("DeprecatedEnv = %v, want the two moved knobs", cfg.DeprecatedEnv)
		}
		for _, want := range []string{"MAX_ATTEMPTS", "STABILITY_SECONDS"} {
			found := false
			for _, got := range cfg.DeprecatedEnv {
				if got == want {
					found = true
				}
			}
			if !found {
				t.Errorf("DeprecatedEnv missing %s: %v", want, cfg.DeprecatedEnv)
			}
		}
	})

	t.Run("WORK_DIR is env's permanent home", func(t *testing.T) {
		t.Setenv("WORK_DIR", t.TempDir())
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if len(cfg.DeprecatedEnv) != 0 {
			t.Errorf("WORK_DIR never deprecates: DeprecatedEnv = %v", cfg.DeprecatedEnv)
		}
	})

	t.Run("the deprecated env form still wins, as documented", func(t *testing.T) {
		// v1.3.x/v1.4.0 honors the env form — the warning changes nothing.
		t.Setenv("MAX_ATTEMPTS", "10")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.MaxAttempts != 10 {
			t.Errorf("MaxAttempts = %d, want the env value 10 still honored", cfg.MaxAttempts)
		}
	})
}

// DEBUG_LOGGING joins the documented surfaces (ADR 0013): a config.json
// key and a (deprecated) env form, default off — its true default all
// along, whatever the repo compose used to set by accident.
func TestDebugLoggingConfigSurface(t *testing.T) {
	t.Setenv("INPUT_DIR", t.TempDir())
	t.Setenv("OUTPUT_DIR", t.TempDir())
	t.Setenv("CONFIG_DIR", t.TempDir())
	dir, _ := os.LookupEnv("CONFIG_DIR")

	t.Run("default off", func(t *testing.T) {
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.DebugLogging {
			t.Error("debug logging must default to off")
		}
	})

	t.Run("json enables it", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "config.json"),
			[]byte(`{"DEBUG_LOGGING": true}`), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !cfg.DebugLogging {
			t.Error("the config.json key did not enable debug logging")
		}
		// The setting's config.json form is the canonical home —
		// DEBUG_LOGGING itself must not deprecate. (The three dir
		// keys this test sets as plumbing legitimately do; that is
		// ADR 0014's own test's concern, not this one's.)
		for _, got := range cfg.DeprecatedEnv {
			if got == "DEBUG_LOGGING" {
				t.Errorf("a config.json-only setting must not deprecate itself: %v", cfg.DeprecatedEnv)
			}
		}
	})
}

// TestShippedExampleIsCopySafe pins config.example.json (ADR 0013's
// reference file) on two properties: it is valid JSON — operators
// copy it verbatim, so a parse error would break a deployment the
// moment it followed our own docs — and every value is the baked-in
// default, with no orchestrator key in sight, so an unedited copy
// changes nothing until it is edited. The canonical object below is
// deliberate duplication: if the example drifts, this test names
// the diff — the same discipline that pins the builtin preset
// against the Dockerfile.
func TestShippedExampleIsCopySafe(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "config.example.json"))
	if err != nil {
		t.Fatalf("reading the shipped example: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("the shipped example must be valid JSON (operators copy it verbatim): %v", err)
	}

	const canonical = `{
  "INPUT_DIR": "/input",
  "OUTPUT_DIR": "/output",
  "PRESET_FILE": "/config/preset.json",
  "PRESET_NAME": "handbrake-batch default",
  "HAND_BRAKE": "/usr/local/bin/HandBrakeCLI",
  "FFPROBE": "/usr/bin/ffprobe",
  "DRY_RUN": 0,
  "MAX_JOBS": 1,
  "STABILITY_SECONDS": 60,
  "MAX_ATTEMPTS": 5,
  "SHUTDOWN_GRACE": 300,
  "POLL_INTERVAL": "5s",
  "HISTORY_MAX_ENTRIES": 10000,
  "SKIP_EXISTING_ON_START": 0,
  "DEBUG_LOGGING": 0,
  "JOURNAL_VOUCH": 1,
  "ALPHA_IGNORE_PREFIXES": ["the"],
  "OUTPUT_MAPPINGS": []
}`
	var want map[string]any
	if err := json.Unmarshal([]byte(canonical), &want); err != nil {
		t.Fatalf("the canonical object does not parse: %v", err)
	}

	if len(got) != len(want) {
		t.Fatalf("config.example.json key set drifted: got %d keys, want %d — no orchestrator keys (INPUT_DIR, …) belong here", len(got), len(want))
	}
	for key, wantVal := range want {
		gotVal, ok := got[key]
		if !ok {
			t.Errorf("config.example.json lost the documented key %q", key)
			continue
		}
		if fmt.Sprint(gotVal) != fmt.Sprint(wantVal) {
			t.Errorf("config.example.json %s = %v, want the baked-in default %v — an unedited copy must change nothing", key, gotVal, wantVal)
		}
	}
	for key := range got {
		if _, ok := want[key]; !ok {
			t.Errorf("config.example.json carries %q, which is not a documented config.json key", key)
		}
	}
}

// ADR 0014: the path knobs join the deprecation list — INPUT_DIR,
// OUTPUT_DIR (config.json keys now; compose never interpolates
// them) and CONFIG_DIR (hardcoded to /config, -config-dir flag
// escape). WORK_DIR stays env forever: compose interpolates it for
// the healthcheck.
func TestDeprecatedEnvListsPathKnobs(t *testing.T) {
	t.Setenv("INPUT_DIR", t.TempDir())
	t.Setenv("OUTPUT_DIR", t.TempDir())
	t.Setenv("CONFIG_DIR", t.TempDir())
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for _, want := range []string{"INPUT_DIR", "OUTPUT_DIR", "CONFIG_DIR"} {
		found := false
		for _, got := range cfg.DeprecatedEnv {
			if got == want {
				found = true
			}
		}
		if !found {
			t.Errorf("DeprecatedEnv missing %s: %v", want, cfg.DeprecatedEnv)
		}
	}
}

// JOURNAL_VOUCH (ADR 0016): a journal entry matching the source's
// fingerprint vouches completion even when the encoded file has
// moved on. Defaults ON — the deployments that need it shouldn't
// have to set anything — and only explicit falsy values disarm it.
// config.json-only: new knobs get no deprecated env form.
func TestJournalVouchConfigSurface(t *testing.T) {
	t.Setenv("INPUT_DIR", t.TempDir())
	t.Setenv("OUTPUT_DIR", t.TempDir())
	t.Setenv("CONFIG_DIR", t.TempDir())
	dir, _ := os.LookupEnv("CONFIG_DIR")

	t.Run("default on", func(t *testing.T) {
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !cfg.JournalVouch {
			t.Error("the journal vouch must default on (ADR 0016)")
		}
	})

	t.Run("json disarms it, falsy values only", func(t *testing.T) {
		// "off" needs quotes (a bare word is not JSON); 0 and false
		// are bare JSON values.
		for _, val := range []string{"0", "false", `"off"`} {
			if err := os.WriteFile(filepath.Join(dir, "config.json"),
				[]byte(`{"JOURNAL_VOUCH": `+val+`}`), 0o644); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load(%s): %v", val, err)
			}
			if cfg.JournalVouch {
				t.Errorf("JOURNAL_VOUCH=%s did not disarm the vouch", val)
			}
		}
	})

	t.Run("a truthy json value keeps it armed", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "config.json"),
			[]byte(`{"JOURNAL_VOUCH": 1}`), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !cfg.JournalVouch {
			t.Error("JOURNAL_VOUCH=1 must keep the vouch armed")
		}
	})
}

// ALPHA_IGNORE_PREFIXES (issue #70, ADR 0019): the leading words
// ignored when the {{alpha}} token buckets a title. config.json-only
// (a list); the shipped default ignores "the".
func TestAlphaIgnorePrefixesSurface(t *testing.T) {
	t.Setenv("INPUT_DIR", t.TempDir())
	t.Setenv("OUTPUT_DIR", t.TempDir())
	t.Setenv("CONFIG_DIR", t.TempDir())
	dir, _ := os.LookupEnv("CONFIG_DIR")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.AlphaIgnorePrefixes) != 1 || strings.ToLower(cfg.AlphaIgnorePrefixes[0]) != "the" {
		t.Errorf("default = %v, want [the]", cfg.AlphaIgnorePrefixes)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"),
		[]byte(`{"ALPHA_IGNORE_PREFIXES": ["The", "A", "L'"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.AlphaIgnorePrefixes) != 3 || cfg.AlphaIgnorePrefixes[2] != "L'" {
		t.Errorf("custom list = %v", cfg.AlphaIgnorePrefixes)
	}
}
