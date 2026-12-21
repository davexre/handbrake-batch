package selection

import "testing"


// ADR 0018's one-shot overrides: the escape hatch for a rule that
// mis-fired (issue #68's mislabeled "Forced" track).
func TestOverrideApply(t *testing.T) {
	d := &Decision{
		Audio:    AudioDecision{Track: 1, Language: "eng", Reason: ReasonEnglishAudio},
		Subtitle: SubtitleDecision{Mode: ModeForced, Track: 2},
	}
	// Subtitles off — the motivating case.
	d.Apply(Override{SubtitleMode: ModeNone})
	if d.Subtitle.Mode != ModeNone || d.Subtitle.Track != 0 {
		t.Fatalf("none override = %+v", d.Subtitle)
	}
	// The audio override replaces the pick and marks itself for the
	// encode-details record.
	d.Apply(Override{AudioTrack: 3})
	if d.Audio.Track != 3 || d.Audio.Reason != "operator override" {
		t.Fatalf("audio override = %+v", d.Audio)
	}
	// Zero values change nothing; track-needing modes are refused
	// silently (the menu offers track-free modes only).
	d2 := &Decision{Subtitle: SubtitleDecision{Mode: ModeForced, Track: 2}}
	d2.Apply(Override{SubtitleMode: ModeForced})
	if d2.Subtitle.Track != 2 {
		t.Fatal("a track-needing mode must not clear the rule's pick")
	}
}
