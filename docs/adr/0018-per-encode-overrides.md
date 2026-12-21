# Per-encode overrides: the one-shot escape hatch

Issue #68, the operator's 2026-12-21 answers recorded on it: a
re-encode can override the subtitle mode (none — the motivating
mislabeled-"Forced" case — or Foreign Audio Scan) and/or the audio
track pick; one-shot only; expressed through a Re-encode options
menu; sequenced alone (issue #15 later joins the surface).

Mechanism: `selection.Override` rides the re-encode command body →
`EnqueueWith` stamps it on the fresh cycle → the worker hands it to
`Encode` → `Decision.Apply` forces it before anything renders — so
the exact invocation and the encode-details record (ADR 0017) show
what actually ran, reason marked "operator override." Track-needing
modes (forced, full English) are deliberately not menu-expressible
without choosing a track; the menu offers the track-free modes and
"next audio track" (recorded track + 1). The journal needs nothing:
the overridden encode supersedes its completion normally.

Considered and declined: durable per-path rules (no case, second
store), audio-picker modals (the ADR-deferred detail — the +1
menu item covers the live need), combining with #15's multi-preset
machinery (sequenced separately per the recorded answer).
