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
// Selection policy's scan mode rides on Foreign Audio Search. Since
// issue #36 (ADR 0008) the contract has a second seam: the watcher
// translates the preset's AudioList into per-track CLI flags, because
// HandBrakeCLI ignores AudioList for --audio tracks — a preset the
// translation rejects means HandBrakeCLI's default audio, silently.
// This pins both seams so the preset file and the code cannot drift
// apart — the failure mode ADR 0001 was written about, one file over.
func TestDefaultPresetMeetsSelectionContract(t *testing.T) {
	path := filepath.Join("..", "..", "..", "default-preset.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the shipped default preset is missing: %v", err)
	}

	var preset struct {
		PresetList []struct {
			PresetName           string   `json:"PresetName"`
			AudioCopyMask        []string `json:"AudioCopyMask"`
			AudioEncoderFallback string   `json:"AudioEncoderFallback"`
			AudioList            []struct {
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
	// The two-slot contract, enforced since ADR 0008: slot 1 is Auto
	// Passthru of the selected track ("the original, even if it's
	// 2 channel" — the operator's words), slot 2 the AAC fallback
	// every player can decode.
	if p.AudioList[0].AudioEncoder != "copy" || p.AudioList[1].AudioEncoder != "av_aac" {
		t.Fatalf("audio encoders = [%s, %s], want copy + av_aac (Auto Passthru plus a playable AAC fallback, ADR 0008)", p.AudioList[0].AudioEncoder, p.AudioList[1].AudioEncoder)
	}
	// The Auto Passthru mask, the operator's 2026-12-04 decision:
	// aac, ac3, eac3 ride the passthrough (mp3 was declined);
	// everything else takes AudioEncoderFallback. An empty mask would
	// make copy fall back on every source — never passthrough.
	if len(p.AudioCopyMask) != 3 || p.AudioCopyMask[0] != "aac" || p.AudioCopyMask[1] != "ac3" || p.AudioCopyMask[2] != "eac3" {
		t.Fatalf("AudioCopyMask = %v, want exactly [aac ac3 eac3] (the operator's passthrough decision, ADR 0008)", p.AudioCopyMask)
	}
	if p.AudioEncoderFallback != "ac3" {
		t.Fatalf("AudioEncoderFallback = %q, want ac3 (non-masked sources encode to AC3, the operator's decision, ADR 0008)", p.AudioEncoderFallback)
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
