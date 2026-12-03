package encode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"handbrake-batch/watcher/internal/config"
)

// The shipped default preset is a code contract, not just data
// (ADR 0006): buildArgs duplicates the one selected English audio
// track into the preset's audio output slots (--audio N,N) and the
// Selection policy's scan mode rides on Foreign Audio Search. This
// pins the seam so the preset file and the code cannot silently drift
// apart — the failure mode ADR 0001 was written about, one file over.
func TestDefaultPresetMeetsSelectionContract(t *testing.T) {
	path := filepath.Join("..", "..", "..", "default-preset.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the shipped default preset is missing: %v", err)
	}

	var preset struct {
		PresetList []struct {
			PresetName string `json:"PresetName"`
			AudioList  []struct {
				AudioEncoder string `json:"AudioEncoder"`
			} `json:"AudioList"`
			SubtitleAddForeignAudioSearch bool    `json:"SubtitleAddForeignAudioSearch"`
			VideoEncoder                  string  `json:"VideoEncoder"`
			VideoQualitySlider            float64 `json:"VideoQualitySlider"`
		} `json:"PresetList"`
	}
	if err := json.Unmarshal(data, &preset); err != nil {
		t.Fatalf("the shipped default preset does not parse: %v", err)
	}
	if len(preset.PresetList) != 1 {
		t.Fatalf("the shipped default has %d presets, want exactly 1 (PRESET_NAME is static by design)", len(preset.PresetList))
	}
	p := preset.PresetList[0]

	// The name must equal the config default: a mismatch means the
	// first real encode fails to find the preset.
	t.Setenv("PRESET_NAME", "") // empty = fall through to the default
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if p.PresetName != cfg.PresetName {
		t.Fatalf("preset JSON name %q != config default PRESET_NAME %q — the watcher would pass a name HandBrakeCLI cannot find", p.PresetName, cfg.PresetName)
	}

	// The Selection duplication contract: exactly two audio slots.
	if len(p.AudioList) != 2 {
		t.Fatalf("the default preset has %d audio slots, want exactly 2 — buildArgs passes --audio N,N (the Selection contract, ADR 0006)", len(p.AudioList))
	}
	if p.AudioList[0].AudioEncoder != "copy:ac3" || p.AudioList[1].AudioEncoder != "av_aac" {
		t.Fatalf("audio encoders = [%s, %s], want copy:ac3 + av_aac (survival passthrough plus a playable AAC fallback)", p.AudioList[0].AudioEncoder, p.AudioList[1].AudioEncoder)
	}

	// The scan mode's counterpart: Foreign Audio Search enabled.
	if !p.SubtitleAddForeignAudioSearch {
		t.Error("Foreign Audio Search is off; the Selection policy's scan mode depends on it")
	}

	// The operator's kept parameters (ADR 0006): documented, pinned.
	if p.VideoEncoder != "x264" || p.VideoQualitySlider != 18.0 {
		t.Errorf("video encoder/quality = %s/%v, want the documented default (x264 RF18)", p.VideoEncoder, p.VideoQualitySlider)
	}

	// Issue #21's other half: the ReBurn file is gone from the repo.
	if _, err := os.Stat(filepath.Join("..", "..", "..", "ReBurn for HB (linux) 1.x v1.0.json")); !os.IsNotExist(err) {
		t.Error("the ReBurn preset still ships in the repo (issue #21 asked for its removal)")
	}
}
