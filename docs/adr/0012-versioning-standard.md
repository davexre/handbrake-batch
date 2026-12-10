# Versioning standard: what breaking means, and removals owe a warning release

Issue #44: the README's Releasing section carried a one-line policy —
fixes → patch, features → minor, behavior-contract changes → major;
you pick the number each time — enough to pick numbers, not enough
to decide edge cases. "When we hit a breaking change, should we bump
the major version? Minor? What should our standard be, here?"

## The questions, answered by the operator (2026-12-09)

- **What counts as breaking?** Anything that can change a running
  deployment's behavior without the operator acting: a config knob
  that stops being read (an env var silently ignored reverts a
  deployment to defaults), a changed default, moved state, a
  changed file format (sidecar, journal), or a new startup refusal
  (something that used to start now doesn't). The class is
  *behavior changed without action* — not merely "an interface
  moved."
- **Do removals owe a warning release first?** Yes — the standing
  deprecation rule: a surface slated for removal keeps working for
  one release, logging a loud warning that names its replacement;
  the release after that removes it, and any still-set value logs
  at startup as ignored. A missed migration is visible, never
  silent.
- **Per-release latitude?** The operator still picks the number
  each release — but the changelog (and the ADR behind the change)
  names the call and why, so the recovery path for the next cold
  start can reconstruct the judgment, not just the result.

## Considered Options

- **Warning windows for every breaking class** — declined: a
  changed default or a moved state file cannot "keep working" under
  a warning; the rule is scoped to *removed surfaces*, the one
  class where operator config would silently revert to defaults.
- **Automated semver enforcement** — declined: a solo-operator
  repo; the changelog's named call is the audit trail, and a tool
  would enforce the easy half (the number) while the judgment (the
  why) stays human either way.

## Consequences

- The README's Releasing section grows the one-liner into the
  standard: the triad, the definition of breaking, and the
  deprecation rule.
- The rule's first demonstration is deliberate and immediate: the
  config-surface migration (issue #43, the next workstream) removes
  env support for the behavioral knobs — so v1.3.0 re-homes them
  into config.json while the env forms keep working and warn, and
  v2.0.0 removes them with ignored-value logs. The standard and its
  first application ship in the same cycle, each citing the other.
- Ledger row 12 opened. Docs-only: no watcher code, no
  buildVersion bump, no smoke.
