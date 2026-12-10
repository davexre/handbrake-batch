package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"handbrake-batch/watcher/internal/journal"
)

// Config holds all watcher configuration. Values come from environment
// variables, with an optional flat JSON file at /config/config.json as an
// override source. Environment variables are authoritative.
type Config struct {
	InputDir      string
	OutputDir     string
	ConfigDir     string
	PresetFile    string
	PresetName    string
	HandBrake     string
	FFProbe       string
	DryRun        bool
	MaxJobs       int
	StabilitySec  int
	MaxAttempts   int
	ShutdownGrace time.Duration
	PollInterval  time.Duration
	// DebugLogging enables the poller's verbose logging (ADR 0013):
	// a config.json key like every other behavioral knob. Until now
	// the poller read the DEBUG_LOGGING env var directly — outside
	// every documented surface — and the repo compose turned it on by
	// accident of history; the default is off, as it always truly
	// was.
	DebugLogging bool
	// HistoryMaxEntries bounds the append-only completion journal
	// (<output>/.history.jsonl); the oldest entries are pruned first.
	HistoryMaxEntries int
	// APIPort is the dashboard + HTTP API listen port (ADR 0003).
	// No auth by decision: the LAN is the trust boundary.
	APIPort int
	// SkipExistingOnStart activates the startup-skip census at the
	// startup where it first appears (ADR 0009): files present in the
	// input tree at that moment are durably recorded as skipped —
	// held, failed, and already-journaled files are honored — and
	// only files that arrive or change afterwards are processed. The
	// census runs once per activation (a marker records it ran).
	SkipExistingOnStart bool
	// OutputMappings is the ordered OUTPUT_MAPPINGS rule list
	// (ADR 0010): regex rewrites of the input-relative path into the
	// output-relative path, first match wins, an unmatched path
	// mirrors. config.json-only — a list has no env form — making it
	// config.json's first structured key; every other key still
	// mirrors an env var name.
	OutputMappings []OutputMappingSpec
	// WorkDir is the work root (ADR 0011): where the watcher keeps
	// everything that is not an output — the .processing staging
	// tree, .failed sidecars, the journal, the heartbeat, and the
	// startup-census marker — mirroring the output tree's
	// structure. Empty means OUTPUT_DIR: a deployment that sets
	// nothing is byte-identical to the pre-option layout, and the
	// startup that first sees a different value migrates the legacy
	// state files into it.
	WorkDir string
	// DeprecatedEnv lists the config.json keys whose env forms are
	// set in this deployment (ADR 0013). The env forms still work
	// in v1.3.0 — each entry is logged at startup naming its
	// config.json home — and are removed in v2.0.0, where the
	// same list is what stops being read.
	DeprecatedEnv []string
}

// DeprecatedEnvKeys are the knobs config.json owns (ADR 0013): env
// forms still honored in v1.3.0, deprecated with a startup warning,
// removed in v2.0.0. The orchestrator-level keys (INPUT_DIR,
// OUTPUT_DIR, WORK_DIR, CONFIG_DIR, API_PORT) are deliberately
// absent: env is their permanent home — compose interpolates them
// for mounts, ports, and the healthcheck before the watcher exists.
var DeprecatedEnvKeys = []string{
	"PRESET_FILE",
	"PRESET_NAME",
	"HAND_BRAKE",
	"FFPROBE",
	"DRY_RUN",
	"MAX_JOBS",
	"STABILITY_SECONDS",
	"MAX_ATTEMPTS",
	"SHUTDOWN_GRACE",
	"POLL_INTERVAL",
	"HISTORY_MAX_ENTRIES",
	"SKIP_EXISTING_ON_START",
	"DEBUG_LOGGING",
}

// OutputMappingSpec is one OUTPUT_MAPPINGS rule exactly as written in
// config.json: a regex matched against the input-relative path and
// the substitution producing the output-relative path. Strings only,
// deliberately — discovery owns the compile and the semantics, so a
// spec that survives this package can still be refused there for
// being un-compilable.
type OutputMappingSpec struct {
	Match   string `json:"match"`
	Replace string `json:"replace"`
}

var defaults = map[string]string{
	"INPUT_DIR":           "/input",
	"OUTPUT_DIR":          "/output",
	"CONFIG_DIR":          "/config",
	"PRESET_FILE":         "/config/preset.json",
	"PRESET_NAME":         "handbrake-batch default",
	"HAND_BRAKE":          "/usr/local/bin/HandBrakeCLI",
	"FFPROBE":             "/usr/bin/ffprobe",
	"DRY_RUN":             "0",
	"MAX_JOBS":            "1",
	"STABILITY_SECONDS":   "60",
	"MAX_ATTEMPTS":        "5",
	"SHUTDOWN_GRACE":      "300",
	"POLL_INTERVAL":       "5s",
	"HISTORY_MAX_ENTRIES": "10000",
	"API_PORT":            "8080",
}

// envOrDefault returns the environment variable value, or the baked-in
// default if unset or empty.
func envOrDefault(key string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaults[key]
}

// envBool parses a truthy environment variable ("1", "true", "yes", "on").
func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// envInt parses an environment variable as int, returning the default on
// parse failure.
func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// envDuration parses a Go duration string from the environment, returning
// the default on parse failure.
func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

// Load reads configuration from environment variables, then applies an
// optional /config/config.json flat JSON file as overrides. Environment
// variables remain authoritative — JSON values that collide with set env
// vars are ignored.
func Load() (*Config, error) {
	cfg := &Config{
		InputDir:            envOrDefault("INPUT_DIR"),
		OutputDir:           envOrDefault("OUTPUT_DIR"),
		ConfigDir:           envOrDefault("CONFIG_DIR"),
		PresetFile:          envOrDefault("PRESET_FILE"),
		PresetName:          envOrDefault("PRESET_NAME"),
		HandBrake:           envOrDefault("HAND_BRAKE"),
		FFProbe:             envOrDefault("FFPROBE"),
		DryRun:              envBool("DRY_RUN"),
		MaxJobs:             envInt("MAX_JOBS", 1),
		StabilitySec:        envInt("STABILITY_SECONDS", 60),
		MaxAttempts:         envInt("MAX_ATTEMPTS", 5),
		ShutdownGrace:       envDuration("SHUTDOWN_GRACE", 300*time.Second),
		PollInterval:        envDuration("POLL_INTERVAL", 5*time.Second),
		HistoryMaxEntries:   envInt("HISTORY_MAX_ENTRIES", journal.DefaultMaxEntries),
		APIPort:             envInt("API_PORT", 8080),
		SkipExistingOnStart: envBool("SKIP_EXISTING_ON_START"),
		DebugLogging:        envBool("DEBUG_LOGGING"),
		WorkDir:             envOrDefault("WORK_DIR"),
	}

	// ADR 0013's deprecation surface: every moved knob set in the
	// environment is honored (env stays authoritative this release)
	// but flagged, so the operator's migration to config.json is a
	// logged fact rather than a surprise at v2.0.
	for _, key := range DeprecatedEnvKeys {
		if os.Getenv(key) != "" {
			cfg.DeprecatedEnv = append(cfg.DeprecatedEnv, key)
		}
	}

	// Apply config.json overrides only for env vars that are not explicitly
	// set in the environment.
	overrides, err := loadJSONOverrides(cfg.ConfigDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("loading config.json: %w", err)
	}
	if overrides != nil {
		applyJSONOverrides(cfg, overrides)
		// OUTPUT_MAPPINGS is config.json's first structured key
		// (ADR 0010): a list, so it has no env form to defer to.
		// Unlike the flat keys — which skip malformed values
		// silently, matching their env-var fallback behavior — a
		// malformed mapping list is a hard error: the rules decide
		// where files get written, and half-read rules are worse
		// than none.
		if raw, ok := overrides["OUTPUT_MAPPINGS"]; ok {
			specs, err := parseOutputMappings(raw)
			if err != nil {
				return nil, fmt.Errorf("config.json OUTPUT_MAPPINGS: %w", err)
			}
			cfg.OutputMappings = specs
		}
	}

	// The work root defaults to the output tree (ADR 0011): an unset
	// WORK_DIR means the pre-option layout, sidecars next to outputs
	// and all. Resolved after every override source so the default
	// follows wherever OUTPUT_DIR ended up.
	if cfg.WorkDir == "" {
		cfg.WorkDir = cfg.OutputDir
	}

	return cfg, nil
}

// parseOutputMappings decodes the OUTPUT_MAPPINGS key's raw JSON into
// rule specs, rejecting anything that is not a list of {match,
// replace} objects.
func parseOutputMappings(raw json.RawMessage) ([]OutputMappingSpec, error) {
	var specs []OutputMappingSpec
	if err := json.Unmarshal(raw, &specs); err != nil {
		return nil, fmt.Errorf(`must be a list of {"match": "...", "replace": "..."} objects: %w`, err)
	}
	for i, s := range specs {
		if s.Match == "" {
			return nil, fmt.Errorf("rule %d: match must not be empty", i+1)
		}
	}
	return specs, nil
}

// flatOverride maps JSON keys to setter closures on the Config.
type flatOverride struct {
	key     string
	setFunc func(*Config, string) error
}

// jsonKeys maps config.json field names to setter closures.
func jsonKeys() []flatOverride {
	return []flatOverride{
		{"INPUT_DIR", func(c *Config, v string) error { c.InputDir = v; return nil }},
		{"OUTPUT_DIR", func(c *Config, v string) error { c.OutputDir = v; return nil }},
		{"CONFIG_DIR", func(c *Config, v string) error { c.ConfigDir = v; return nil }},
		{"PRESET_FILE", func(c *Config, v string) error { c.PresetFile = v; return nil }},
		{"PRESET_NAME", func(c *Config, v string) error { c.PresetName = v; return nil }},
		{"HAND_BRAKE", func(c *Config, v string) error { c.HandBrake = v; return nil }},
		{"FFPROBE", func(c *Config, v string) error { c.FFProbe = v; return nil }},
		{"DRY_RUN", func(c *Config, v string) error {
			c.DryRun = strings.ToLower(strings.TrimSpace(v)) == "1" ||
				strings.ToLower(strings.TrimSpace(v)) == "true"
			return nil
		}},
		{"SKIP_EXISTING_ON_START", func(c *Config, v string) error {
			c.SkipExistingOnStart = strings.ToLower(strings.TrimSpace(v)) == "1" ||
				strings.ToLower(strings.TrimSpace(v)) == "true"
			return nil
		}},
		{"MAX_JOBS", func(c *Config, v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return err
			}
			c.MaxJobs = n
			return nil
		}},
		{"STABILITY_SECONDS", func(c *Config, v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return err
			}
			c.StabilitySec = n
			return nil
		}},
		{"MAX_ATTEMPTS", func(c *Config, v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return err
			}
			c.MaxAttempts = n
			return nil
		}},
		{"SHUTDOWN_GRACE", func(c *Config, v string) error {
			d, err := time.ParseDuration(v)
			if err != nil {
				return err
			}
			c.ShutdownGrace = d
			return nil
		}},
		{"POLL_INTERVAL", func(c *Config, v string) error {
			d, err := time.ParseDuration(v)
			if err != nil {
				return err
			}
			c.PollInterval = d
			return nil
		}},
		{"DEBUG_LOGGING", func(c *Config, v string) error {
			c.DebugLogging = strings.ToLower(strings.TrimSpace(v)) == "1" ||
				strings.ToLower(strings.TrimSpace(v)) == "true"
			return nil
		}},
		{"HISTORY_MAX_ENTRIES", func(c *Config, v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return err
			}
			c.HistoryMaxEntries = n
			return nil
		}},
		{"API_PORT", func(c *Config, v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return err
			}
			c.APIPort = n
			return nil
		}},
		{"WORK_DIR", func(c *Config, v string) error { c.WorkDir = v; return nil }},
	}
}

// loadJSONOverrides reads /config/config.json if present and returns a map
// of key -> raw value. Returns os.ErrNotExist if the file is absent.
func loadJSONOverrides(configDir string) (map[string]json.RawMessage, error) {
	path := configDir + "/config.json"
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var overrides map[string]json.RawMessage
	if err := json.Unmarshal(data, &overrides); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return overrides, nil
}

// applyJSONOverrides applies JSON values only for keys whose env var is not
// explicitly set in the environment.
func applyJSONOverrides(cfg *Config, overrides map[string]json.RawMessage) {
	keys := jsonKeys()
	for _, k := range keys {
		// Skip if the env var is explicitly set.
		if os.Getenv(k.key) != "" {
			continue
		}
		raw, ok := overrides[k.key]
		if !ok {
			continue
		}
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			// Try numeric/bool directly.
			if err := k.setFunc(cfg, string(raw)); err != nil {
				continue
			}
			continue
		}
		if err := k.setFunc(cfg, s); err != nil {
			continue
		}
	}
}
