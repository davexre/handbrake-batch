# Path surface: the mounts are the contract

The v1.3.0 soak (2026-12-10) put a real deployment in front of the
v1.3.x surface and it broke three ways, all the same disease: env
forms for things the orchestrator never needed to know. The
operator's compose carried host paths in `INPUT_DIR`, `OUTPUT_DIR`,
and `CONFIG_DIR` while the volumes mounted container paths — the
watcher watched a phantom directory, read no config.json, and sat
inert while reporting a healthy start.

## The questions, answered by the operator (2026-12-10)

- **`INPUT_DIR` / `OUTPUT_DIR` → config.json?** Yes. ADR 0013
  misclassified them: compose never interpolates them — the volume
  mount targets are the contract, and the watcher's defaults
  (`/input`, `/output`) already match them. Their env forms existed
  purely as a chance to be wrong, and the soak was wrong in exactly
  that chance. A standard-mount deployment now sets nothing; a
  nonstandard mount target is a one-time config.json override like
  any other knob.
- **`CONFIG_DIR` hardcoded to `/config`?** Yes — the bootstrap
  locator is an image contract, the same way
  `/app/default-preset.json` is. A `-config-dir` flag is the escape
  for non-docker runs and the smokes.
- **`WORK_DIR` moves too?** No — the one genuine exception. Compose
  cannot read config.json, and the healthcheck must agree with the
  watcher about where the heartbeat lives; moving `WORK_DIR` splits
  that value into two sources that drift. It stays env permanently,
  alongside `API_PORT` and identity. The refined principle: **env
  is exactly what compose interpolates — nothing else.** (The
  healthcheck itself now reads the *container's* runtime env via
  `CMD-SHELL` + `$$`, so there is one source there too.)
- **A phantom input at startup?** Refuse to start, like the preset
  gate (ADR 0008's revised decision): a nonexistent `INPUT_DIR` is
  a broken deployment, and a visible restart-loop with the reason
  in `docker logs` beats an invisible zombie. The soak's watcher
  ran "healthy" for a whole session against a directory that did
  not exist.

## The mechanism

The three env forms join `DeprecatedEnvKeys` — v1.4.0 honors them
with the same startup warning as the behavioral knobs (an operator
mid-migration sees the same named-key guidance), and **v2.0.0
removes them bundled with the behavioral knobs**, answering issue
#50's "single-change or bundled" question with its first candidate.
`CONFIG_DIR` resolution becomes: `-config-dir` flag, then the
(deprecated) env form, then the hardcoded `/config`. The Dockerfile
stops declaring the trio — the image declaring a knob's env form
is the exact offense PR #52 fixed for the behavioral set, and the
contract test now pins the image to **no ENV declarations at all**,
so the class is dead rather than trimmed.

The refusal gate lands in v1.4.0 with the preset-gate precedent as
its versioning argument: a new startup refusal, but one that fires
only on a deployment that was already nonfunctional. The changelog
names the call.

## Considered Options

- **Move `WORK_DIR` into config.json with the rest** — declined:
  the healthcheck coupling. Compose cannot read config.json, and
  the soak's own healthcheck drift was the demonstration.
- **Warn-and-continue on a missing input dir** — declined: a mount
  that appears later is not a real Docker behavior, and the soak
  showed what the silent path costs — hours of "it isn't
  processing" with a healthy-looking log.
- **Keep the current split, fix only the examples** — declined: the
  operator's own outage is the counterexample. Defaults plus
  config.json cover the standard deployment with nothing to
  mis-set; every env form for a watcher-only knob is a footgun
  waiting for its compose file.

## Consequences

- README's Configuration tables reshuffle: `INPUT_DIR`/`OUTPUT_DIR`
  join the config.json table; `CONFIG_DIR`'s row becomes the
  hardcoded-mount note plus the flag escape; the deprecation note
  extends to all three; `WORK_DIR` is documented as the lone
  remaining path env. Both compose examples shrink accordingly —
  the service environment is `WORK_DIR` (and identity), nothing
  else.
- `config.example.json` gains the two dir keys at their defaults,
  and its copy-safe test follows.
- The smokes migrate from the `CONFIG_DIR` env to the
  `-config-dir` flag (their `-input-dir`/`-output-dir` flags are
  unaffected — flags were never deprecated).
- The Dockerfile's ENV block disappears entirely;
  `TestDockerfileDeclaresNoDeprecatedEnv` becomes
  pin-no-ENV-at-all.
- buildVersion bumps so the soak identifies the build.
- Ledger row 14 opened; the env removals bundle into issue #50's
  v2.0 event.
