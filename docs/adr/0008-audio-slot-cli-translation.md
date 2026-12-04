# The two-slot audio contract, actually enforced

Issue #36: encodes came out with two identical 6-channel AAC tracks
instead of the passthrough + ProLogic pair the preset describes. The
preset file was never the problem — the command line was.

## The mechanism (receipts)

HandBrakeCLI's `--audio` switches job building to explicit-tracks mode:

- each listed track is appended as a bare dict holding only its source
  number (`add_audio`, `test/test.c`), and the preset's own track
  selection is forced off (`AudioTrackSelectionBehavior: "none"`);
- the preset's `AudioList` — the per-slot encoders the GUI would apply —
  is never consulted for those tracks;
- with no `--aencoder` on the command line, the CLI stamps the
  container-default encoder (AAC for MP4) onto every explicit track and
  leaves mixdown and bitrate to its own defaults.

Two identical AAC 5.1 tracks at ~371 kb/s is exactly that: the video
half of the preset applied, the audio half silently discarded — since
the hbbatch port, whose command line the Go build inherited verbatim.

Reproduced on the release image (master-built HandBrakeCLI, synthetic
sources, the watcher's exact invocation), pre-fix:

| source audio | shipped preset, watcher args |
|---|---|
| ac3 5.1 | `aac,6 + aac,6` |
| eac3 5.1 | `aac,6 + aac,6` |
| aac stereo | `aac,2 + aac,2` |

## The questions, answered by the operator (2026-12-04)

- **Slot 1 — passthrough of the original, always.** "If there's no
  surround on the track, we should just pass through the original for
  the first track, even if it's 2 channel format." Slot 1 is therefore
  Auto Passthru (`copy`), and the mask naming what may pass into the
  MP4 is **aac, ac3, eac3** (mp3 was offered and declined). Anything
  else — DTS, FLAC, Opus, … — takes the fallback encoder.
- **Fallback — keep AC3.** The preset's existing
  `AudioEncoderFallback: "ac3"` stays: a non-masked slot-1 source
  encodes to AC3 with an auto mixdown (5.1 stays 5.1, stereo stays
  stereo).
- **Untranslatable preset — warn and encode anyway.** If the preset
  has a slot count other than exactly 2, or has a slot the translation
  doesn't cover (quality-mode audio), the watcher logs a loud warning
  and issues today's command line — HandBrakeCLI's default audio.
  Queue liveness over a hard failure; a startup refusal was offered
  and declined.
- **A preset HandBrakeCLI cannot load — refuse to start.** The first
  soak of this workstream started against a stale `/config/preset.json`
  (the ReBurn-era file, whose only preset is the old name) while the
  new build requests "handbrake-batch default": HandBrakeCLI dumped
  its preset catalog and exited 2 on every attempt, so the whole tree
  burned attempt budgets against a failure that could never clear —
  and the durable-state design (restarts re-arm unspent budgets) made
  the retry cycle hard to escape by hand. The operator's revised call,
  same day: unreadable file, unparseable JSON, or a missing preset
  **name** is a broken deployment, not a per-file failure — the
  watcher now refuses to start on it (`VerifyPreset`, a
  `log.Fatalf` alongside the other config-class fatals). This
  supersedes nothing above: a preset that *loads* but doesn't
  translate stays warn-and-encode-anyway, because those encodes still
  run.
- **A deployment that mounts no preset file uses the one baked into
  the image.** The same soak's second lesson: the "default preset"
  required a manual copy to the config mount, and nothing automated
  that step — the new startup gate turned the stale mount into a
  crash loop, twice. The Dockerfile now bakes
  `default-preset.json` into the image, and the watcher falls back
  to it only when the configured `PRESET_FILE` is absent (a startup
  log line names both paths). A mounted file stays authoritative —
  present-but-broken still refuses to start — and the compose
  config mount stays read-only: writing a default into the
  operator's config directory was considered and rejected on exactly
  that constraint.

Fix-candidate evidence that settled the shape (same harness):

| source | `copy:ac3` slot 1 | `copy` + mask slot 1 |
|---|---|---|
| ac3 5.1 | `ac3,6 + aac,2` | `ac3,6 + aac,2` |
| eac3 5.1 | `aac,2` — **slot 1 dropped** | `eac3,6 + aac,2` |
| aac stereo | (unchanged) | `aac,2 + aac,2` (original passed through) |
| flac 5.1 | (unchanged) | `ac3,6 + aac,2` (fallback) |

## Considered Options

- **`copy:ac3` slot 1 (ADR 0006 as written)** — rejected on evidence:
  an EAC3 source (common for streaming content) drops slot 1 entirely,
  leaving a single stereo AAC track. Passing through only one codec
  cannot honor "the original, even if it's 2 channel".
- **Hard-code the slot settings in `buildArgs`** — rejected: the preset
  file is the single source of truth for encoding parameters; flags
  hard-coded in Go would silently override every custom preset's slots,
  the exact drift ADR 0001 was written against.
- **Drop `--audio`, let the preset select tracks** — rejected: Selection
  is the code contract (which track, which language, subtitle pairing);
  delegating it to HandBrake unravels ADR 0001.

## Consequences

- The watcher translates the preset's `AudioList` to per-track CLI
  flags at startup — for the shipped preset, `--aencoder copy,av_aac
  --mixdown none,dpl2 --ab 384,192 --arate auto,48` — because the
  command line is the only channel HandBrakeCLI honors for `--audio`
  tracks. The translation lives in one place (`internal/encode`), the
  preset stays the contract, and a characterization test pins the full
  command the watcher issues.
- `default-preset.json` changes with the code: slot 1 becomes `copy`
  with `AudioCopyMask: ["aac","ac3","eac3"]`. They ship together — an
  old `copy:ac3` preset under the new code reproduces the EAC3
  slot-drop above, so an upgrading deployment must re-copy
  `default-preset.json` to its config mount (README notes it; the soak
  covers it).
- An empty `AudioCopyMask` alongside a `copy` slot draws its own
  warning: with mask 0, `hb_autopassthru_get_encoder` can only return
  the fallback — passthrough that never passes anything. The preset
  shipped exactly this footgun, silently, until now.
- Quality-mode slots (`AudioTrackQualityEnable`) are not translated in
  v1 — they take the warn-and-encode-anyway path. The shipped preset
  is bitrate-mode.
- The startup gate changes what the process-level smokes need: both
  now mount the real `default-preset.json` as their `PRESET_FILE`, so
  every fake-binary invocation exercises the real slot translation,
  and a broken preset fails the smoke the same way it would fail a
  deployment — at startup, loudly.
- The image bakes the default preset at `/app/default-preset.json`
  and `cmd/watcher`'s `builtinPresetFile` names that path — one
  contract in two files, pinned by
  `TestBuiltinPresetPathMatchesDockerfile` so they cannot drift. A
  bare `docker compose up` now encodes with the shipped default; the
  README's quick start no longer requires the manual copy.
- Outputs change: files encoded before this carried two default AAC
  tracks; new encodes carry the passthrough pair. Existing journaled
  outputs stay skipped — re-encoding any of them is a per-file operator
  decision via the existing Re-encode command.
- `buildVersion` bumps so the soak identifies the build.
