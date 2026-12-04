package encode

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
)

// audioSlots is the per-output-slot audio settings carried on the
// HandBrakeCLI command line. HandBrakeCLI ignores the preset's
// AudioList for tracks selected with --audio — each such track is
// appended as a bare dict and every setting must ride the CLI — so the
// watcher translates the preset's AudioList into these flags at
// startup (issue #36, ADR 0008). The preset stays the single source of
// truth; the command line is the only channel HandBrake honors.
type audioSlots struct {
	encoders    []string // --aencoder, one token per output slot
	mixdowns    []string // --mixdown, one token per output slot
	bitrates    []string // --ab, one value per output slot; nil = omit the flag
	samplerates []string // --arate, one token per output slot
}

// args renders the translated slot settings as HandBrakeCLI flags, in
// slot order. A nil receiver renders nothing: the warn-and-encode
// policy (ADR 0008) leaves both slots to HandBrakeCLI's own defaults —
// loudly logged at startup, never a silent guess.
func (s *audioSlots) args() []string {
	if s == nil {
		return nil
	}
	args := []string{
		"--aencoder", strings.Join(s.encoders, ","),
		"--mixdown", strings.Join(s.mixdowns, ","),
	}
	if s.bitrates != nil {
		args = append(args, "--ab", strings.Join(s.bitrates, ","))
	}
	return append(args,
		"--arate", strings.Join(s.samplerates, ","),
	)
}

// presetSlot is one AudioList entry of a HandBrake preset. Only the
// fields the slot translation needs are modeled; everything else in a
// real preset file passes through json.Unmarshal untouched.
type presetSlot struct {
	AudioEncoder            string      `json:"AudioEncoder"`
	AudioMixdown            string      `json:"AudioMixdown"`
	AudioBitrate            json.Number `json:"AudioBitrate"`
	AudioSamplerate         string      `json:"AudioSamplerate"`
	AudioTrackQualityEnable bool        `json:"AudioTrackQualityEnable"`
}

type presetEntry struct {
	PresetName    string       `json:"PresetName"`
	AudioList     []presetSlot `json:"AudioList"`
	AudioCopyMask []string     `json:"AudioCopyMask"`
}

// loadPresetEntry reads the preset file and finds the named preset.
// Its failures are the fatal class: a file HandBrakeCLI cannot read or
// parse, or a name it cannot find, means no encode in the tree can
// even start (HandBrakeCLI dumps its preset catalog and exits 2). The
// watcher refuses to start on these — VerifyPreset is the gate main
// runs — rather than burn every file's attempt budget against a
// broken deployment.
func loadPresetEntry(presetFile, presetName string) (*presetEntry, error) {
	data, err := os.ReadFile(presetFile)
	if err != nil {
		return nil, fmt.Errorf("reading preset file: %w", err)
	}

	var preset struct {
		PresetList []presetEntry `json:"PresetList"`
	}
	if err := json.Unmarshal(data, &preset); err != nil {
		return nil, fmt.Errorf("parsing preset JSON: %w", err)
	}

	for i := range preset.PresetList {
		if preset.PresetList[i].PresetName == presetName {
			return &preset.PresetList[i], nil
		}
	}
	return nil, fmt.Errorf("preset %q not found in %s", presetName, presetFile)
}

// VerifyPreset checks that HandBrakeCLI will be able to load the named
// preset at all: the file is readable, parses as a preset, and
// contains presetName. The watcher refuses to start when this fails
// (the operator's 2026-12-04 decision, after the soak incident: a
// preset HandBrakeCLI cannot find dooms every encode in the tree
// before it starts, while restarts keep re-arming the failures).
// Translation failures — an AudioList the slot translation can't
// honor — are deliberately not fatal: encodes still run there, under
// the warn-and-encode-anyway policy.
func VerifyPreset(presetFile, presetName string) error {
	_, err := loadPresetEntry(presetFile, presetName)
	return err
}

// loadAudioSlots translates the named preset's AudioList — exactly
// two slots, the Selection duplication contract (ADR 0006) — into
// per-slot CLI settings. Translation problems return an error and the
// caller's policy is warn-and-encode-anyway (ADR 0008):
//
//   - an AudioList with a slot count other than exactly 2;
//   - a slot with no AudioEncoder, or one in quality mode
//     (AudioTrackQualityEnable — not translated in v1; the shipped
//     preset is bitrate-mode).
//
// The fatal classes (unreadable, unparseable, name not found) surface
// here too, for callers that skip VerifyPreset; in the running
// watcher main has already refused to start on them.
//
// Token validity beyond structure is HandBrakeCLI's own business: the
// values pass through verbatim so the two programs can never disagree
// about what a token means.
func loadAudioSlots(presetFile, presetName string) (*audioSlots, error) {
	entry, err := loadPresetEntry(presetFile, presetName)
	if err != nil {
		return nil, err
	}
	if len(entry.AudioList) != 2 {
		return nil, fmt.Errorf("preset %q has %d audio slots, want exactly 2 — buildArgs passes --audio N,N (the Selection contract, ADR 0006)",
			presetName, len(entry.AudioList))
	}

	slots := &audioSlots{
		encoders:    make([]string, 2),
		mixdowns:    make([]string, 2),
		samplerates: make([]string, 2),
	}
	bitrates := make([]string, 2)
	haveBitrates := true

	for i, slot := range entry.AudioList {
		if slot.AudioEncoder == "" {
			return nil, fmt.Errorf("preset %q audio slot %d has no AudioEncoder", presetName, i+1)
		}
		if slot.AudioTrackQualityEnable {
			return nil, fmt.Errorf("preset %q audio slot %d uses quality mode (AudioTrackQualityEnable), which the translation does not support — switch the slot to bitrate mode or extend the translation (ADR 0008)",
				presetName, i+1)
		}
		slots.encoders[i] = slot.AudioEncoder

		// HandBrakeCLI's unset mixdown token is "none"
		// (HB_AMIXDOWN_NONE); an empty field means the same thing.
		slots.mixdowns[i] = slot.AudioMixdown
		if slots.mixdowns[i] == "" {
			slots.mixdowns[i] = "none"
		}

		// Bitrates pass through verbatim ("384" stays "384"). A slot
		// without a positive bitrate drops the whole --ab flag rather
		// than half-translating: HandBrakeCLI then picks each track's
		// bitrate itself.
		bitrate, err := slot.AudioBitrate.Float64()
		if err != nil || bitrate <= 0 {
			haveBitrates = false
		} else {
			bitrates[i] = slot.AudioBitrate.String()
		}

		// "auto" is HandBrakeCLI's own token for same-as-source; an
		// empty field means the same thing.
		slots.samplerates[i] = slot.AudioSamplerate
		if slots.samplerates[i] == "" {
			slots.samplerates[i] = "auto"
		}
	}
	if haveBitrates {
		slots.bitrates = bitrates
	}

	// With a copy mask of 0, hb_autopassthru_get_encoder can only ever
	// return the fallback: passthrough that never passes anything. The
	// shipped preset carried exactly this footgun silently until the
	// mask landed (ADR 0008) — anyone reintroducing it should hear
	// about it at startup, not discover it in their library.
	hasCopy := slots.encoders[0] == "copy" || slots.encoders[1] == "copy"
	if hasCopy && len(entry.AudioCopyMask) == 0 {
		log.Printf("encode: preset %q uses Auto Passthru (copy) with an empty AudioCopyMask — nothing can ever pass through, every source takes the fallback encoder; add the codecs you want passed through to AudioCopyMask (ADR 0008)",
			presetName)
	}

	return slots, nil
}
