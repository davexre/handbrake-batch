package encode

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"handbrake-batch/watcher/internal/selection"
)

// writeScript creates an executable shell script in t.TempDir().
func writeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// shq quotes s for safe interpolation into a shell script.
func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// fakeFFProbe returns an ffprobe stand-in that prints the given fixture
// JSON regardless of input.
func fakeFFProbe(t *testing.T, fixture string) string {
	t.Helper()
	return writeScript(t, "cat "+shq(fixture))
}

// fakeHandBrake returns a HandBrakeCLI stand-in that emits a fixed output
// (progress flood + work result), then exits with the given code.
func fakeHandBrake(t *testing.T, code int) string {
	t.Helper()
	return writeScript(t, strings.Join([]string{
		`printf '%s\r' 'Encoding: task 1 of 1, 45.32 % (x fps)'`,
		`printf '%s\r' 'Encoding: task 1 of 1, 100 % (x fps)'`,
		`echo 'libhb: work result = 0'`,
		`exit ` + strconv.Itoa(code),
	}, "\n"))
}

// findSelectionFixture locates a selection test fixture by name prefix.
func findSelectionFixture(t *testing.T, prefix string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join("..", "selection", "testdata", prefix+"*.json"))
	if err != nil || len(matches) == 0 {
		t.Fatalf("fixture %s*.json not found: %v", prefix, err)
	}
	return matches[0]
}

// newTestEncoder wires an Encoder to fakes and returns it plus an input file.
func newTestEncoder(t *testing.T, handBrake string) (*Encoder, string) {
	t.Helper()
	enc := NewEncoder(handBrake,
		fakeFFProbe(t, findSelectionFixture(t, "case_01_english_audio_forced_disposition")),
		"/config/preset.json", "TestPreset", false)

	input := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(input, []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	return enc, input
}

func TestEncodeSuccessStreamsProgressAndMasksNothing(t *testing.T) {
	enc, input := newTestEncoder(t, fakeHandBrake(t, 0))
	output := filepath.Join(t.TempDir(), ".processing", "movie.m4v")

	var seen []float64
	result, err := enc.Encode(context.Background(), input, output, func(pct float64) {
		seen = append(seen, pct)
	}, nil)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}

	if !result.Success {
		t.Fatalf("expected success, got %+v", result)
	}
	if got, want := seen, []float64{45.32, 100}; !reflect.DeepEqual(got, want) {
		t.Errorf("progress callback saw %v, want %v", got, want)
	}
	if result.LastProgress == "" || !strings.Contains(result.LastProgress, "100 %") {
		t.Errorf("LastProgress = %q, want the final 100 %% frame", result.LastProgress)
	}
	// The progress flood must not survive into the excerpt, but the work
	// result line must.
	if strings.Contains(result.Stderr, "Encoding: task") {
		t.Errorf("excerpt leaked progress frames: %q", result.Stderr)
	}
	if !strings.Contains(result.Stderr, "libhb: work result = 0") {
		t.Errorf("excerpt lost the work result line: %q", result.Stderr)
	}
	// The selection ran and is reported on the result.
	if result.Decision == nil || result.Decision.Audio.Track != 1 {
		t.Errorf("Decision = %+v, want audio track 1", result.Decision)
	}
}

func TestEncodeMasksNonZeroExitWhenWorkResultIsZero(t *testing.T) {
	// HandBrakeCLI's known quirk: exits 2 (wrong input) even when the
	// encode succeeded internally.
	enc, input := newTestEncoder(t, fakeHandBrake(t, 2))
	output := filepath.Join(t.TempDir(), ".processing", "movie.m4v")

	result, err := enc.Encode(context.Background(), input, output, nil, nil)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !result.Success || result.ExitCode != 0 {
		t.Errorf("expected masked success, got exit=%d success=%v", result.ExitCode, result.Success)
	}
}

func TestEncodeFailureKeepsExitCode(t *testing.T) {
	// No work-result line in the output: a genuine failure.
	hb := writeScript(t, strings.Join([]string{
		`printf '%s\r' 'Encoding: task 1 of 1, 12.5 %'`,
		`echo 'ERROR: could not read the source'`,
		`exit 3`,
	}, "\n"))
	enc, input := newTestEncoder(t, hb)
	output := filepath.Join(t.TempDir(), ".processing", "movie.m4v")

	result, err := enc.Encode(context.Background(), input, output, nil, nil)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if result.Success || result.Skip {
		t.Fatalf("expected failure, got %+v", result)
	}
	if result.ExitCode != 3 {
		t.Errorf("ExitCode = %d, want 3", result.ExitCode)
	}
	if !strings.Contains(result.Stderr, "could not read the source") {
		t.Errorf("excerpt lost the error line: %q", result.Stderr)
	}
	if !strings.Contains(result.LastProgress, "12.5 %") {
		t.Errorf("LastProgress = %q, want the 12.5 %% frame", result.LastProgress)
	}
}

func TestEncodeSkipsWhenProbeFails(t *testing.T) {
	badProbe := writeScript(t, "echo 'ffprobe exploded' >&2\nexit 1")
	enc := NewEncoder(fakeHandBrake(t, 0), badProbe, "/config/preset.json", "P", false)
	input := filepath.Join(t.TempDir(), "movie.mkv")
	os.WriteFile(input, []byte("fake"), 0o644)

	result, err := enc.Encode(context.Background(), input, filepath.Join(t.TempDir(), "o.m4v"), nil, nil)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !result.Skip || result.Success {
		t.Fatalf("expected skip, got %+v", result)
	}
	if !strings.Contains(result.Stderr, "probe failed") {
		t.Errorf("Stderr = %q, want probe failure", result.Stderr)
	}
}

func TestEncodeSkipsWhenNoAudio(t *testing.T) {
	enc := NewEncoder(fakeHandBrake(t, 0),
		fakeFFProbe(t, findSelectionFixture(t, "case_07_no_audio")),
		"/config/preset.json", "P", false)
	input := filepath.Join(t.TempDir(), "movie.mkv")
	os.WriteFile(input, []byte("fake"), 0o644)

	result, err := enc.Encode(context.Background(), input, filepath.Join(t.TempDir(), "o.m4v"), nil, nil)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !result.Skip || result.Success {
		t.Fatalf("expected skip, got %+v", result)
	}
	if !strings.Contains(result.Stderr, "no audio") {
		t.Errorf("Stderr = %q, want the no-audio skip", result.Stderr)
	}
}

func TestEncodeDryRunSkipsWithoutExecuting(t *testing.T) {
	// If the dry run executed the "binary", the script would fail loudly.
	boom := writeScript(t, "echo 'SHOULD NOT RUN' >&2\nexit 42")
	enc := NewEncoder(boom,
		fakeFFProbe(t, findSelectionFixture(t, "case_01_english_audio_forced_disposition")),
		"/config/preset.json", "P", true)
	input := filepath.Join(t.TempDir(), "movie.mkv")
	os.WriteFile(input, []byte("fake"), 0o644)

	result, err := enc.Encode(context.Background(), input, filepath.Join(t.TempDir(), "o.m4v"), nil, nil)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !result.Skip {
		t.Fatalf("expected dry-run skip, got %+v", result)
	}
	if !strings.Contains(result.Stderr, "DRY RUN") ||
		!strings.Contains(result.Stderr, "--preset-import-file") {
		t.Errorf("Stderr = %q, want the printed command", result.Stderr)
	}
}

// The exact HandBrakeCLI command the watcher issues, characterized
// against the shipped preset: hbbatch's construction (preset, the
// Selection duplication --audio N,N, burned-in subtitle decision,
// input/output) plus, since issue #36 (ADR 0008), the translated
// per-slot audio settings HandBrakeCLI requires for --audio tracks.
// Reading the real preset file here — not a fixture — keeps this the
// end-to-end alarm: a preset or translation drift shows up as a
// command-line diff.
func TestBuildArgsConstructsWatcherCommand(t *testing.T) {
	enc := NewEncoder("/usr/local/bin/HandBrakeCLI", "/usr/bin/ffprobe",
		filepath.Join("..", "..", "..", "default-preset.json"), "handbrake-batch default", false)

	forced := &selection.Decision{
		Audio:    selection.AudioDecision{Track: 2, Reason: selection.ReasonEnglishAudio},
		Subtitle: selection.SubtitleDecision{Mode: selection.ModeForced, Track: 3},
	}
	got := enc.buildArgs(forced, "/input/Show/S01E01.mkv", "/output/.processing/Show/S01E01.m4v")
	want := []string{
		"--preset-import-file", filepath.Join("..", "..", "..", "default-preset.json"),
		"--preset", "handbrake-batch default",
		"--audio", "2,2",
		"--aencoder", "copy,av_aac",
		"--mixdown", "none,dpl2",
		"--ab", "384,192",
		"--arate", "auto,48",
		"--subtitle", "3",
		"--subtitle-burned", "1",
		"--metadata", "title=S01E01",
		"-i", "/input/Show/S01E01.mkv",
		"-o", "/output/.processing/Show/S01E01.m4v",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("forced args:\n got:  %q\n want: %q", got, want)
	}

	scan := &selection.Decision{
		Audio:    selection.AudioDecision{Track: 1, Reason: selection.ReasonNoEnglish},
		Subtitle: selection.SubtitleDecision{Mode: selection.ModeScan},
	}
	got = enc.buildArgs(scan, "/in.mkv", "/out.m4v")
	want = []string{
		"--preset-import-file", filepath.Join("..", "..", "..", "default-preset.json"),
		"--preset", "handbrake-batch default",
		"--audio", "1,1",
		"--aencoder", "copy,av_aac",
		"--mixdown", "none,dpl2",
		"--ab", "384,192",
		"--arate", "auto,48",
		"--subtitle", "scan",
		"--subtitle-burned", "1",
		"--metadata", "title=out",
		"-i", "/in.mkv",
		"-o", "/out.m4v",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("scan args:\n got:  %q\n want: %q", got, want)
	}
}

// The warn-and-encode-anyway path (ADR 0008): a preset the translation
// cannot honor still encodes — with today's legacy command line, both
// slots left to HandBrakeCLI's own defaults. NewEncoder logs the
// warning; this pins that no per-slot audio flags leak into the
// command.
func TestBuildArgsOmitsAudioFlagsWhenTranslationFails(t *testing.T) {
	enc := NewEncoder("/usr/local/bin/HandBrakeCLI", "/usr/bin/ffprobe",
		filepath.Join(t.TempDir(), "missing-preset.json"), "handbrake-batch default", false)

	got := enc.buildArgs(&selection.Decision{
		Audio:    selection.AudioDecision{Track: 1, Reason: selection.ReasonEnglishAudio},
		Subtitle: selection.SubtitleDecision{Mode: selection.ModeScan},
	}, "/in.mkv", "/out.m4v")

	joined := strings.Join(got, " ")
	if !strings.Contains(joined, "--audio 1,1") {
		t.Errorf("args %q lost the Selection duplication (--audio 1,1)", joined)
	}
	for _, flag := range []string{"--aencoder", "--mixdown", "--ab", "--arate"} {
		if strings.Contains(joined, flag) {
			t.Errorf("args %q carry %q from a failed translation — the policy is HandBrakeCLI defaults, not half-translated slots", joined, flag)
		}
	}
}

func TestSummarizeOutputStripsProgressAndKeepsTail(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 100; i++ {
		b.WriteString("Encoding: task 1 of 1, " + strconv.Itoa(i) + " %\r")
	}
	for i := 0; i < 50; i++ {
		b.WriteString("diagnostic line " + strconv.Itoa(i) + "\n")
	}
	out := []byte(b.String())

	got := SummarizeOutput(out, 40)
	if strings.Contains(got, "Encoding: task") {
		t.Errorf("progress frames leaked into excerpt")
	}
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != 40 {
		t.Fatalf("excerpt kept %d lines, want 40", len(lines))
	}
	if !strings.Contains(lines[len(lines)-1], "diagnostic line 49") {
		t.Errorf("excerpt tail should keep the last diagnostic, got %q", lines[len(lines)-1])
	}
}

// The rendered invocation honors a one-shot override (ADR 0018):
// no subtitle flags at all for ModeNone, the forced audio ordinal
// otherwise — and the recorded Decision shows what actually ran.
func TestEncodeRendersOverride(t *testing.T) {
	enc, _ := newTestEncoder(t, fakeHandBrake(t, 0))
	input := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(input, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "o.m4v")
	result, err := enc.Encode(context.Background(), input, output, nil,
		&selection.Override{SubtitleMode: selection.ModeNone, AudioTrack: 2})
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	joined := strings.Join(result.Args, " ")
	if strings.Contains(joined, "--subtitle") {
		t.Fatalf("ModeNone still renders subtitle flags: %s", joined)
	}
	if !strings.Contains(joined, "--audio 2,2") {
		t.Fatalf("audio override not rendered: %s", joined)
	}
	if result.Decision.Audio.Reason != "operator override" {
		t.Errorf("the recorded reason hides the override: %+v", result.Decision.Audio)
	}
}


// The Title tag matches the saved name wherever the file lands
// (issue #72, ADR 0020): nested mirrored paths, mapped trees, and
// alpha buckets all derive from the output base name.
func TestBuildArgsTitleMatchesSavedName(t *testing.T) {
	enc := NewEncoder("/hb", "/fp", "/p.json", "p", false)
	d := &selection.Decision{
		Audio:    selection.AudioDecision{Track: 1, Reason: selection.ReasonEnglishAudio},
		Subtitle: selection.SubtitleDecision{Mode: selection.ModeNone},
	}
	for _, out := range []string{
		"/work/.processing/Show/S01E01.m4v",
		"/work/.processing/Film Library/B/The Blues Brothers.m4v",
		"/out/plain.m4v",
	} {
		args := enc.buildArgs(d, "/in/x.mkv", out)
		want := strings.TrimSuffix(filepath.Base(out), filepath.Ext(out))
		found := false
		for i, a := range args {
			if a == "--metadata" && i+1 < len(args) && args[i+1] == "title="+want {
				found = true
			}
		}
		if !found {
			t.Errorf("args for %s carry no title=%q: %q", out, want, args)
		}
	}
}
