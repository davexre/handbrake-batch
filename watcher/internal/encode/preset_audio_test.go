package encode

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The golden translation: the shipped default preset must yield the
// exact flags the ADR 0008 evidence was gathered with. If either the
// preset or the translation changes, this test is the alarm — and the
// characterization test on buildArgs (encode_test.go) shows the
// resulting command line.
func TestLoadAudioSlotsGoldenDefaultPreset(t *testing.T) {
	slots, err := loadAudioSlots(filepath.Join("..", "..", "..", "default-preset.json"), "handbrake-batch default")
	if err != nil {
		t.Fatalf("the shipped preset must translate: %v", err)
	}
	want := &audioSlots{
		encoders:    []string{"copy", "av_aac"},
		mixdowns:    []string{"none", "dpl2"},
		bitrates:    []string{"384", "192"},
		samplerates: []string{"auto", "48"},
	}
	if !reflect.DeepEqual(slots, want) {
		t.Errorf("translated slots:\n got:  %+v\n want: %+v", slots, want)
	}

	gotArgs := slots.args()
	wantArgs := []string{
		"--aencoder", "copy,av_aac",
		"--mixdown", "none,dpl2",
		"--ab", "384,192",
		"--arate", "auto,48",
	}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Errorf("rendered flags:\n got:  %q\n want: %q", gotArgs, wantArgs)
	}
}

// A nil translation renders nothing: the warn-and-encode-anyway policy
// (ADR 0008) issues today's command line, and HandBrakeCLI's defaults
// own both slots.
func TestAudioSlotsNilRendersNoFlags(t *testing.T) {
	var slots *audioSlots
	if got := slots.args(); got != nil {
		t.Errorf("nil slots rendered %q, want no flags", got)
	}
}

// The startup gate (ADR 0008): VerifyPreset answers exactly one
// question — can HandBrakeCLI load this preset at all? The shipped
// preset must verify; the fatal classes (unreadable, unparseable,
// name missing) must fail it, because main refuses to start on them.
// Translation failures are not its business: a preset with a broken
// AudioList still loads, so VerifyPreset passes it to the
// warn-and-encode-anyway path.
func TestVerifyPreset(t *testing.T) {
	if err := VerifyPreset(filepath.Join("..", "..", "..", "default-preset.json"), "handbrake-batch default"); err != nil {
		t.Fatalf("the shipped preset must verify: %v", err)
	}

	dir := t.TempDir()
	stale := filepath.Join(dir, "stale.json")
	if err := os.WriteFile(stale, []byte(`{"PresetList":[{"PresetName":"ReBurn for HB (linux) 1.x v1.0"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	malformed := filepath.Join(dir, "malformed.json")
	if err := os.WriteFile(malformed, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A translation-shaped failure (1 slot, say) is NOT VerifyPreset's
	// to reject: the preset loads, encodes run, warn-and-encode-anyway
	// governs the audio shape.
	loadsBadShape := filepath.Join(dir, "bad-shape.json")
	if err := os.WriteFile(loadsBadShape, []byte(`{"PresetList":[{"PresetName":"P","AudioList":[{}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		err   error
		parts []string
	}{
		{"unreadable file", VerifyPreset(filepath.Join(dir, "nope.json"), "P"), []string{"reading preset file"}},
		{"malformed JSON", VerifyPreset(malformed, "P"), []string{"parsing preset JSON"}},
		{"stale name", VerifyPreset(stale, "handbrake-batch default"), []string{"not found"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.err == nil {
				t.Fatal("expected an error, got none")
			}
			for _, part := range tc.parts {
				if !strings.Contains(tc.err.Error(), part) {
					t.Errorf("error %q does not carry %q", tc.err.Error(), part)
				}
			}
		})
	}

	// A translation-shaped failure is not VerifyPreset's to reject: the
	// preset loads, encodes run, and warn-and-encode-anyway owns the
	// audio shape.
	if err := VerifyPreset(loadsBadShape, "P"); err != nil {
		t.Errorf("a loadable preset with a broken AudioList must verify: %v", err)
	}
}

// Every structural failure must land in the warn-and-encode-anyway
// path with a reason the operator can act on — never a half
// translation or a silent default.
func TestLoadAudioSlotsStructuralFailures(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}

	slot := func(encoder string) string {
		return `{"AudioEncoder":"` + encoder + `","AudioMixdown":"dpl2","AudioBitrate":192,"AudioSamplerate":"48"}`
	}
	twoSlots := func(a, b string) string {
		return `{"PresetList":[{"PresetName":"P","AudioList":[` + slot(a) + `,` + slot(b) + `]}]}`
	}

	cases := []struct {
		name  string
		file  string
		parts []string // substrings the error must carry
	}{
		{
			name:  "unreadable file",
			file:  filepath.Join(dir, "nope.json"),
			parts: []string{"reading preset file"},
		},
		{
			name:  "malformed JSON",
			file:  write("malformed.json", "{not json"),
			parts: []string{"parsing preset JSON"},
		},
		{
			name:  "preset name not found",
			file:  write("other-name.json", strings.Replace(twoSlots("copy", "av_aac"), `"PresetName":"P"`, `"PresetName":"Other"`, 1)),
			parts: []string{"not found"},
		},
		{
			name:  "one slot",
			file:  write("one-slot.json", `{"PresetList":[{"PresetName":"P","AudioList":[`+slot("copy")+`]}]}`),
			parts: []string{"1 audio slots", "want exactly 2"},
		},
		{
			name:  "three slots",
			file:  write("three-slots.json", `{"PresetList":[{"PresetName":"P","AudioList":[`+slot("copy")+`,`+slot("av_aac")+`,`+slot("av_aac")+`]}]}`),
			parts: []string{"3 audio slots", "want exactly 2"},
		},
		{
			name:  "slot without encoder",
			file:  write("empty-encoder.json", twoSlots("", "av_aac")),
			parts: []string{"slot 1", "no AudioEncoder"},
		},
		{
			name:  "quality-mode slot",
			file:  write("quality-mode.json", `{"PresetList":[{"PresetName":"P","AudioList":[{"AudioEncoder":"av_aac","AudioTrackQualityEnable":true},`+slot("av_aac")+`]}]}`),
			parts: []string{"slot 1", "quality mode"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			slots, err := loadAudioSlots(tc.file, "P")
			if err == nil {
				t.Fatalf("translation succeeded, want an error (got %+v)", slots)
			}
			for _, part := range tc.parts {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not carry %q", err.Error(), part)
				}
			}
		})
	}
}

// Empty fields take HandBrakeCLI's own unset tokens ("none", "auto"),
// and a slot without a positive bitrate drops the whole --ab flag
// rather than half-translating a bitrate pair.
func TestLoadAudioSlotsDefaultsAndBitrateOmission(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preset.json")
	body := `{"PresetList":[{"PresetName":"P","AudioList":[
		{"AudioEncoder":"copy"},
		{"AudioEncoder":"av_aac","AudioMixdown":"dpl2","AudioSamplerate":"48"}
	]}]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	slots, err := loadAudioSlots(path, "P")
	if err != nil {
		t.Fatalf("loadAudioSlots: %v", err)
	}
	if slots.mixdowns[0] != "none" || slots.samplerates[0] != "auto" {
		t.Errorf("empty mixdown/samplerate = %q/%q, want none/auto", slots.mixdowns[0], slots.samplerates[0])
	}
	if slots.bitrates != nil {
		t.Errorf("bitrates = %v with a bitrate-less slot, want the --ab flag omitted entirely", slots.bitrates)
	}
	got := slots.args()
	for _, flag := range got {
		if flag == "--ab" {
			t.Errorf("rendered %q with a bitrate-less slot, want no --ab flag", got)
		}
	}
}

// json.Number is the bitrate field's type on purpose: HandBrake's own
// presets write JSON numbers, but a hand-edited file may carry a
// string ("384") — the translation accepts both and passes the value
// through verbatim either way.
func TestLoadAudioSlotsAcceptsStringBitrate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preset.json")
	if err := os.WriteFile(path, []byte(`{"PresetList":[{"PresetName":"P","AudioList":[
		{"AudioEncoder":"copy","AudioBitrate":"384"},
		{"AudioEncoder":"av_aac","AudioBitrate":192}
	]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	slots, err := loadAudioSlots(path, "P")
	if err != nil {
		t.Fatalf("a string AudioBitrate should translate via json.Number: %v", err)
	}
	if !reflect.DeepEqual(slots.bitrates, []string{"384", "192"}) {
		t.Errorf("bitrates = %v, want [384 192] verbatim from the file", slots.bitrates)
	}
}
