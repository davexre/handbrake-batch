# The default preset: our own file, ReBurn's parameters

The repo shipped a third-party preset — "ReBurn for HB (linux) 1.x
v1.0.json" — as its de-facto default: the `PRESET_NAME` default, the
Dockerfile, compose, and the README all pointed at it. Issue #21 asked
for a default preset of our own and the removal of the ReBurn file.
Reading it closely reframed the task: ReBurn encodes at a **480p
ceiling (720×480), x264 RF18, forced 29.97 CFR**, with legacy x264
option strings (ignored) — parameters the operator's whole encoded
library shares.

The questions, answered by the operator:

- **Video target — keep the 480p parameters.** The new default is
  byte-identical to ReBurn except its name: output compatibility with
  the existing library wins over modernization. Re-authoring the
  parameters (1080p, HEVC, same-source framerate) stays available as a
  future decision — a preset change is a one-file diff plus a soak.
- **Audio — the two-slot contract, unchanged.** AC3 5.1 passthrough +
  AAC 192: the Selection policy duplicates the one chosen English
  track into both slots (`--audio N,N`), so the layout is a code
  contract, and keeping it means zero code change (ADR 0001
  territory untouched).
- **Name — the stable one.** File `default-preset.json`; preset name
  "handbrake-batch default". The name deliberately bakes in no target,
  which the 480p decision proved right: parameters may evolve by future
  decision without renaming anything.

## Considered Options

- **H.264 1080p RF22, same-as-source framerate** (recommended going
  in): the quality fix for ReBurn's dated ceiling and its 29.97 CFR
  judder — rejected for library consistency: new encodes would look
  and size differently from everything already published.
- **HEVC x265**: smaller files, but this repo is CPU-only by default
  and x265 is several times slower per file; rejected for the same
  consistency reason, independent of its other costs.
- **Single AAC slot**: simpler output tree, but the Selection policy's
  duplication contract would change with it — code churn in ADR
  0001's territory for no operator-visible gain.

## Consequences

- ReBurn leaves the repo; every reference (config default, Dockerfile,
  compose, `.env.example`, README) now points at `handbrake-batch
  default`, and a contract test pins the seam: the shipped
  `default-preset.json` parses, carries exactly the two audio slots
  `buildArgs` duplicates into, keeps Foreign Audio Search enabled (the
  Selection scan mode's counterpart), and its name equals the
  config default — preset and code cannot silently drift apart again.
- The default's actual targets are now **documented** in the README's
  preset notes — 480p ceiling, RF18, 29.97 CFR — which the ReBurn era
  never stated; an operator choosing the default now knows what it
  does instead of inheriting a file by convention.
- Outputs are unchanged: same parameters, same name plumbing, same
  Selection behavior. `buildVersion` bumps so the soak identifies the
  build that carries the rename.
- The removal claim is verifiable: the new file is ReBurn's JSON with
  `PresetName` as the only changed field, checked by diff before the
  old file was deleted.
