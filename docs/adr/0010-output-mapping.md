# Output mapping: rewrite where files land

Issue #40: the output tree mirrors the input tree by contract
(GLOSSARY: Input / Output) — `/input/movies/Night.mkv` lands at
`/output/movies/Night.m4v`. The operator wants the freedom to
structure the output tree differently: `/input/movies` →
`/output/Movies`, `/input/tv` → `/output/TV Shows`.

## The questions, answered by the operator (2026-12-06)

- **Mechanism?** Ordered regex + substitution rules, as the issue
  sketched: an `OUTPUT_MAPPINGS` list in `/config/config.json`, each
  entry `{"match": "...", "replace": "..."}`. First match wins; Go
  regexp semantics, `$1` captures included. No env form — a list
  doesn't fit an env var — so config.json gains its first structured
  key, and its "keys mirror the env var names" contract gains an
  amendment (README: Configuration).
- **What happens to a path no rule matches?** It mirrors, exactly as
  today: a deployment with no rules — or a path no rule matches — is
  byte-identical to v1.1.0. The strict alternative (refuse to start
  while any input path is unmapped) was declined: a newly created
  input subfolder would halt the whole pipeline.
- **Milestone shape?** Workstream 10 of two in v1.2.0. The state
  relocation (issue #41) follows and builds on the path consolidation
  this workstream lands.

## The mechanism

Rules rewrite the **input-relative path** (`movies/Night.mkv`), not
the absolute mount path: the same rule file survives mount-point
changes and states the operator's example in one short line. The
rule applies first, the `.m4v` extension swap always last, so rules
that rewrite directories are the common case and a rule that renames
a file never fights the extension contract:

```
movies/Night.mkv   --rule {match: ^movies/, replace: Movies/}-->   Movies/Night.m4v
```

The derivation consolidates into one type, `discovery.Paths` — the
pattern ADR 0001 exists for. Today the input/output/processing dirs
travel as three loose strings through the planner, the API deps, and
the worker, and the derivations are free functions anyone could call
with any dirs. The mapping needs one home, or the planner's final
path and an API handler's final path would drift the first time one
of them forgot a rule. `Paths` owns `Relative` / `Final` /
`Processing`; the planner, the census, every API command handler,
and the worker hold it. The queue stays filesystem-ignorant — jobs
already carry opaque path strings.

Validation follows the preset-gate precedent (ADR 0008): a rule
that won't compile is a broken deployment and the watcher refuses to
start, naming the rule — churning the queue against a config that
cannot be honored is worse than useless. A mapped result that would
escape the output tree (empty, absolute, or climbing with `..`)
cannot always be caught statically — a `$1` capture can build
anything — so it is guarded at apply time: the planner logs the
file, names the result, and encodes nothing. The rule list is
operator config on a LAN-trust deployment; the guard exists so a
mistake cannot write outside the output tree, not to defend against
the operator.

Journal keys, sidecar paths, and census marks all derive from the
mapped final path, so they follow with no changes of their own.

Adopting rules on an existing library moves where the watcher expects
outputs: outputs still sitting at the old mirrored paths are
invisible to the skip oracle, so their sources re-encode under the
new tree. Pre-moving the outputs to the mapped locations avoids the
re-encode — the inferred-completion bootstrap adopts them (skip once,
witnessed on the next encode). Old journal entries keyed at old
paths are inert and age out under the cap.

## Considered Options

- **Literal input→output directory pairs** — declined by the
  operator's sketch: regex + substitution is the asked-for
  mechanism, and a table is its special case.
- **Unmatched refuses to start** — declined (see above): a new
  input subfolder must never halt the pipeline.
- **Rules on absolute mount paths** — declined: mount-coupled config
  is longer and breaks the day a host mount is renamed.
- **An env var form** — declined: a list doesn't fit an env var;
  config.json is the list's home.

## Consequences

- README gains an *Output mapping* section with the rule shape,
  worked examples, the validation contract, and two sharp edges:
  rules are trusted config (captures can craft escaping paths — the
  apply-time guard refuses per-file, loudly), and **two sources must
  never map onto one output path** — the journal keys on output and
  each rediscovery of the "loser" mismatches and re-encodes, so the
  pair re-encodes each other forever. The Configuration section
  documents config.json's first structured key.
- GLOSSARY gains *Output mapping*; Input / Output's
  mirrored-structure sentence gains the mapping's exception.
- A new process-level smoke, `scripts/smoke-output-mapping.sh`,
  drives the workstream with the real binary: mapped encodes land in
  the rewritten tree, an unmatched path still mirrors, the skip
  oracle holds across a restart, and a rule that won't compile
  refuses startup.
- The `Paths` consolidation is the deliberate prerequisite for issue
  #41: where state lives is the next path family to consolidate, and
  the relocation workstream lands on this type instead of fanning
  out over five callers.
- `buildVersion` bumps so the soak identifies the build.
