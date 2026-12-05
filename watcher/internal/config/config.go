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
	DebounceMs    int
	PUID          int
	PGID          int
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
	"DEBOUNCE_MS":         "500",
	"PUID":                "1000",
	"PGID":                "1000",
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
		DebounceMs:          envInt("DEBOUNCE_MS", 500),
		PUID:                envInt("PUID", 1000),
		PGID:                envInt("PGID", 1000),
		HistoryMaxEntries:   envInt("HISTORY_MAX_ENTRIES", journal.DefaultMaxEntries),
		APIPort:             envInt("API_PORT", 8080),
		SkipExistingOnStart: envBool("SKIP_EXISTING_ON_START"),
	}

	// Apply config.json overrides only for env vars that are not explicitly
	// set in the environment.
	overrides, err := loadJSONOverrides(cfg.ConfigDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("loading config.json: %w", err)
	}
	if overrides != nil {
		applyJSONOverrides(cfg, overrides)
	}

	return cfg, nil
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
		{"DEBOUNCE_MS", func(c *Config, v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return err
			}
			c.DebounceMs = n
			return nil
		}},
		{"PUID", func(c *Config, v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return err
			}
			c.PUID = n
			return nil
		}},
		{"PGID", func(c *Config, v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return err
			}
			c.PGID = n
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
