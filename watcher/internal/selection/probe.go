// Package selection ports the ffprobe probing and Selection policy
// (audio/subtitle track choice) that the original hbbatch shell script
// performed, as decided in docs/adr/0001-absorb-hbbatch-into-watcher.md.
//
// The policy is a behavior-preserving port, verified against a bash oracle
// that extracted hbbatch's own selection functions; testdata/golden.txt is
// the frozen record of that characterization (hbbatch's final state is
// retrievable as `git show b990640:hbbatch`). The documented behavior:
//
// Audio selection:
//  1. The first English-equivalent audio track wins.
//  2. Otherwise the first audio track is always used, with a
//     WARNING_NO_ENGLISH reason that flips the subtitle policy to
//     "full English subtitle" mode.
//
// Subtitle selection (English audio present):
//  1. The first English-equivalent Forced subtitle (disposition.forced == 1
//     or title containing "Forced"), burned into the output.
//  2. Otherwise HandBrake's Foreign Audio Scan.
//
// Subtitle selection (no English audio):
//  1. The first English-equivalent NON-forced subtitle, burned in.
//  2. Otherwise Foreign Audio Scan.
package selection

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

// Probe is the parsed ffprobe output for one media file, restricted to the
// stream fields the Selection policy reads.
type Probe struct {
	Streams []Stream `json:"streams"`
}

// Stream is one ffprobe stream entry.
type Stream struct {
	Index       int               `json:"index"`
	CodecType   string            `json:"codec_type"`
	CodecName   string            `json:"codec_name"`
	Disposition Disposition       `json:"disposition"`
	Tags        map[string]string `json:"tags"`
}

// Disposition carries the ffprobe per-stream flags. Only "forced" matters to
// the Selection policy; other flags are present in ffprobe output and are
// ignored on decode.
type Disposition struct {
	Forced int `json:"forced"`
}

// probeArgs is the exact -show_entries spec hbbatch used, so the JSON shape
// this package parses matches what ffprobe emits in the container.
const probeArgs = "stream=index,codec_type,codec_name,disposition:stream_tags=language,LANGUAGE,Language,title,TITLE,Title"

// ProbeFile runs ffprobe on file and parses its stream listing. It mirrors
// hbbatch's probe_file (JSON output, quiet except for errors); the caller
// treats a probe failure as a skip, never a retryable encode failure.
func ProbeFile(ffprobePath, file string) (*Probe, error) {
	cmd := exec.Command(
		ffprobePath,
		"-v", "error",
		"-print_format", "json",
		"-show_entries", probeArgs,
		file,
	)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe: %w", err)
	}
	var p Probe
	if err := json.Unmarshal(out, &p); err != nil {
		// hbbatch validated ".streams" exists before selecting; unparseable
		// or stream-less output fails the same way here.
		return nil, fmt.Errorf("parsing ffprobe output: %w", err)
	}
	return &p, nil
}

// streamsOfType returns the streams of one codec type, in stream order.
// Track numbers in the Selection policy are 1-based ordinals within this
// list, not ffprobe stream indexes.
func (p *Probe) streamsOfType(codecType string) []Stream {
	var out []Stream
	for _, s := range p.Streams {
		if s.CodecType == codecType {
			out = append(out, s)
		}
	}
	return out
}

// tag returns the first PRESENT key among keys, mirroring jq's alternative
// operator (a // b // c): a present-but-empty value wins over a later key,
// and absent keys fall through. A naive "non-empty means present" port
// gets forced-subtitle and language detection wrong (see
// testdata/case_10_empty_language_string.json).
func tag(tags map[string]string, keys ...string) string {
	for _, k := range keys {
		if v, ok := tags[k]; ok {
			return v
		}
	}
	return ""
}

// Language is the stream's language tag: tags.language // tags.LANGUAGE //
// tags.Language, defaulting to "".
func (s Stream) Language() string {
	return tag(s.Tags, "language", "LANGUAGE", "Language")
}

// Title is the stream's title tag: tags.title // tags.TITLE // tags.Title,
// defaulting to "".
func (s Stream) Title() string {
	return tag(s.Tags, "title", "TITLE", "Title")
}

// IsForcedSubtitle mirrors hbbatch's is_forced_subtitle: the stream is
// marked disposition.forced == 1, or its title contains "Forced" (bash
// matched case-insensitively per character via [Ff][Oo][Rr][Cc][Ee][Dd]).
// strings.ToLower is classification-equivalent here: the only non-ASCII
// character whose lowercase is an ASCII letter is the Kelvin sign (K -> k),
// and no matched pattern contains a "k".
func (s Stream) IsForcedSubtitle() bool {
	return s.Disposition.Forced == 1 ||
		strings.Contains(strings.ToLower(s.Title()), "forced")
}
