# Config surface: config.json owns the watcher's knobs

Issue #43: the docker-compose.yml carried eighteen environment
variables, most of them behavioral knobs the watcher decides for
itself at runtime (MAX_ATTEMPTS, STABILITY_SECONDS, PRESET_FILE,
…). The operator's principle: "only have environment in the
docker-compose.yml that's needed prior to the watcher starting —
everything else can/should go into config.json."

## The questions, answered by the operator (2026-12-09)

- **Where is the line?** Env keeps only what the orchestrator must
  know to wire the container before the watcher starts: the mount
  topology (`INPUT_DIR`, `OUTPUT_DIR`, `WORK_DIR` — compose
  interpolates them for volumes and the healthcheck path), the
  bootstrap locator (`CONFIG_DIR` — where config.json lives), the
  host port mapping (`API_PORT`), the process identity
  (`PUID`/`PGID` — the `user:` line), and the build args. Everything
  else — every behavioral knob — is config.json.
- **What happens to the env forms of moved knobs?** ADR 0012's
  deprecation rule, demonstrated: **v1.3.0** re-homes them into
  config.json while the env forms keep working, each logging a loud
  warning that names its config.json key; **v2.0.0** removes them,
  and any still-set value logs at startup as ignored. A missed
  migration is visible, never silent.
- **DEBUG_LOGGING?** Folded into the config package. It was the
  one knob read outside every documented surface — the poller read
  the env var directly, the README table and config.json never
  mentioned it, and the repo compose set it to 1 by accident of
  history. Now it is a config.json key like the rest, default off
  (its true default all along), documented at last.

## The audit the migration forced

Drawing the line honestly meant asking what each knob actually
does — and two turned out to be phantom surfaces:

- **PUID/PGID**: read into the Config struct by no consumer —
  identity is applied by compose's `user:` line before the process
  exists. They stay env (the orchestrator's), and the config
  package stops pretending it owns them; the dead fields are
  removed.
- **DEBOUNCE_MS**: read into the Config struct and consumed by
  nothing since the hbbatch port. Removed rather than migrated.

Both removals are behavior-neutral (nothing consumed them), so they
ride this workstream rather than waiting for a major: the surface
shrinks to what is real.

## The mechanism

The config package gains the one thing the deprecation rule needs:
`Config.DeprecatedEnv` — the list of moved keys whose env forms are
set in this deployment. Load populates it; main logs each entry
naming its config.json home. It is data, not log text, so the
behavior is unit-testable. Env precedence is unchanged for
v1.3.0 — a set env var still wins, now with its warning — and the
moved-keys list is exactly what v2.0.0 deletes.

The smokes migrate with the surface: each writes its behavioral
knobs into its config.json instead of exporting env vars, because
the smokes model deployments, and the new canonical deployment is
config.json. That also gives the migration its own pin — a smoke
log must contain zero deprecation warnings.

## Consequences

- README's Configuration section inverts its framing: the env table
  shrinks to the orchestrator set; the config.json table owns every
  behavioral knob; the deprecation note states the v2.0 removal.
  `.env.example` slims to the orchestrator keys with a commented
  config.json sample for the rest.
- The compose example loses a dozen environment lines.
- v2.0.0's changelog section will name its one change: the env
  forms of the moved knobs are no longer read; every still-set one
  logs as ignored at startup (ADR 0012's removal discipline).
- buildVersion bumps so the soak identifies the build.
- Ledger row 13 opened; the behavior lands as the next commits on
  this branch, stacked on the versioning standard (PR #48) it
  cites.
