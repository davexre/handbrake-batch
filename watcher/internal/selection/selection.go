package selection

import (
	"errors"
	"strings"
)

// ErrNoAudio is returned by Decide when a file has no audio streams. The
// watcher treats it as a skip, exactly as hbbatch treated its NO_AUDIO
// selection: recoverable, no output written, not worth retrying.
var ErrNoAudio = errors.New("no audio tracks found")

// Audio selection reasons, mirroring hbbatch's pipe output.
const (
	// ReasonEnglishAudio marks the first English-equivalent audio track.
	ReasonEnglishAudio = "English audio track"
	// ReasonNoEnglish marks the fallback to the first audio track, and
	// flips the subtitle policy to full-English-subtitle mode.
	ReasonNoEnglish = "WARNING_NO_ENGLISH"
)

// Subtitle selection modes, mirroring hbbatch's select_subtitle output.
const (
	ModeForced  = "forced"  // English forced subtitle, burned in
	ModeEnglish = "english" // full English subtitle, burned in
	ModeScan    = "scan"    // HandBrake Foreign Audio Scan, burned in
)

// Decision is the complete Selection for one file: the chosen audio track,
// the subtitle mode/track, and whether English audio was found.
type Decision struct {
	Audio        AudioDecision
	Subtitle     SubtitleDecision
	EnglishAudio bool
}

// AudioDecision is the chosen input audio track. Track is the 1-based
// ordinal among the file's audio streams (not the ffprobe stream index).
type AudioDecision struct {
	Track    int
	Language string // raw language tag, as ffprobe reported it
	Reason   string // ReasonEnglishAudio or ReasonNoEnglish
	Detail   string // human-readable reason detail for warnings
}

// SubtitleDecision is the chosen subtitle behavior. Track is the 1-based
// ordinal among the file's subtitle streams; it is 0 in scan mode.
type SubtitleDecision struct {
	Mode     string // ModeForced, ModeEnglish, or ModeScan
	Track    int
	Language string
	Title    string
}

// Decide applies the Selection policy to a probe: first the audio track,
// then the subtitle mode (which depends on whether English audio was found).
func Decide(p *Probe) (*Decision, error) {
	audio, err := decideAudio(p)
	if err != nil {
		return nil, err
	}
	englishAudio := audio.Reason != ReasonNoEnglish
	return &Decision{
		Audio:        audio,
		Subtitle:     decideSubtitle(p, englishAudio),
		EnglishAudio: englishAudio,
	}, nil
}

// decideAudio ports hbbatch's select_audio_track:
//
//  1. The first English-equivalent audio track wins.
//  2. Otherwise the first audio track always wins, with a warning reason
//     distinguishing "no language specified" from "explicitly non-English".
func decideAudio(p *Probe) (AudioDecision, error) {
	audios := p.streamsOfType("audio")
	if len(audios) == 0 {
		return AudioDecision{}, ErrNoAudio
	}

	firstLanguage := ""
	for i, s := range audios {
		lang := s.Language()
		if i == 0 {
			firstLanguage = lang
		}
		if IsEnglishLanguage(lang) {
			return AudioDecision{
				Track:    i + 1,
				Language: lang,
				Reason:   ReasonEnglishAudio,
			}, nil
		}
	}

	// No English track anywhere: always fall back to the first audio track.
	normalizedFirst := NormalizeLanguage(firstLanguage)
	switch normalizedFirst {
	case "", "und", "unknown", "unk":
		// hbbatch's ${first_language:-und}: an empty tag prints as "und".
		language := firstLanguage
		if language == "" {
			language = "und"
		}
		return AudioDecision{
			Track:    1,
			Language: language,
			Reason:   ReasonNoEnglish,
			Detail:   "First audio track has no language",
		}, nil
	}
	return AudioDecision{
		Track:    1,
		Language: firstLanguage,
		Reason:   ReasonNoEnglish,
		Detail:   "First audio track is explicitly non-English",
	}, nil
}

// decideSubtitle ports hbbatch's select_subtitle:
//
// With English audio: the first English FORCED subtitle, burned in;
// otherwise Foreign Audio Scan.
//
// Without English audio: the first English NON-forced subtitle, burned in
// (forced tracks are explicitly rejected here — the viewer needs the
// complete translation); otherwise Foreign Audio Scan.
func decideSubtitle(p *Probe, englishAudio bool) SubtitleDecision {
	subs := p.streamsOfType("subtitle")
	track := 0

	if !englishAudio {
		for _, s := range subs {
			track++
			lang, title := s.Language(), s.Title()
			if IsEnglishLanguage(lang) && !s.IsForcedSubtitle() {
				return SubtitleDecision{
					Mode:     ModeEnglish,
					Track:    track,
					Language: lang,
					Title:    title,
				}
			}
		}
		return SubtitleDecision{Mode: ModeScan}
	}

	for _, s := range subs {
		track++
		lang, title := s.Language(), s.Title()
		if IsEnglishLanguage(lang) && s.IsForcedSubtitle() {
			return SubtitleDecision{
				Mode:     ModeForced,
				Track:    track,
				Language: lang,
				Title:    title,
			}
		}
	}
	return SubtitleDecision{Mode: ModeScan}
}

// NormalizeLanguage ports hbbatch's normalize_language: lowercase, replace
// every non-[a-z] with a space, squeeze runs of spaces, trim the ends.
// Bash processed bytes, so a multi-byte character became several spaces
// before squeezing; Go processes runes, so it becomes one. Both forms fail
// every English pattern identically, so classification is preserved.
func NormalizeLanguage(lang string) string {
	lower := strings.ToLower(lang)

	var b strings.Builder
	for _, r := range lower {
		if r >= 'a' && r <= 'z' {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	s := b.String()

	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return strings.TrimSpace(s)
}

// IsEnglishLanguage ports hbbatch's is_english_language case statement.
// The arm ORDER is part of the contract: "australian english" matches the
// *english suffix arm before the australian prefix arm, and "en us"
// matches NOTHING (it is not English) — quirks locked into the golden.
func IsEnglishLanguage(lang string) bool {
	n := NormalizeLanguage(lang)
	switch {
	case n == "en" || n == "eng" || n == "english":
		return true
	case strings.HasPrefix(n, "english "):
		return true
	case strings.HasSuffix(n, "english"):
		return true
	case n == "british" || strings.HasPrefix(n, "british "):
		return true
	case n == "australian" || strings.HasPrefix(n, "australian "):
		return true
	case n == "american" || strings.HasPrefix(n, "american "):
		return true
	case n == "irish" || strings.HasPrefix(n, "irish "):
		return true
	case n == "scottish" || strings.HasPrefix(n, "scottish "):
		return true
	case n == "welsh" || strings.HasPrefix(n, "welsh "):
		return true
	case strings.Contains(n, "english"):
		return true
	}
	return false
}

// ModeNone is the operator-override mode (ADR 0018): no subtitles at
// all — the escape hatch for a mislabeled "Forced" track that was
// full dialogue (issue #68's motivating case).
const ModeNone = "none"

// Override is a one-shot, per-encode change to the business rules
// (ADR 0018, issue #68): an operator's re-encode instruction that
// outranks the Selection's own picks. Zero values mean unchanged.
type Override struct {
	SubtitleMode string `json:"subtitle_mode,omitempty"` // "", or a Mode to force (ModeNone for no subtitles)
	AudioTrack   int    `json:"audio_track,omitempty"`  // 0 = unchanged; otherwise the 1-based ordinal to force
}

// Apply forces the override onto a decided Selection. Called after
// Decide, before buildArgs renders — so the exact invocation and the
// journal's encode-details record (ADR 0017) show the override that
// actually ran, not the rule's original pick.
func (d *Decision) Apply(o Override) {
	if o.SubtitleMode != "" {
		// Modes that need a track (forced, english) are not
		// expressible as a one-line override without choosing the
		// track too; the menu offers track-free modes only (none,
		// scan) and the audio axis carries its own ordinal.
		if o.SubtitleMode == ModeNone || o.SubtitleMode == ModeScan {
			d.Subtitle = SubtitleDecision{Mode: o.SubtitleMode}
		}
	}
	if o.AudioTrack > 0 {
		d.Audio = AudioDecision{Track: o.AudioTrack, Reason: "operator override"}
	}
}
