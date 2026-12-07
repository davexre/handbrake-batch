# State relocation: one work root for everything that is not an output

Issue #41: the output tree carries the watcher's working files — the
`.processing` staging tree, a `.failed` sidecar next to every output
with a failure budget or a hold or a startup skip, the journal, the
heartbeat, the census marker. A deployment may want that tree clean
(read-only for consumers, or simply not littered): "we should allow
our `/output/.processing` directory, and our sidecar files to be
located in another spot."

## The questions, answered by the operator (2026-12-06)

- **What moves?** **Everything that is not an output**: `.processing`,
  the sidecars, the journal, the heartbeat, and the census marker —
  one work root, so the output tree contains only published files.
  The issue's literal scope (`.processing` + sidecars) was offered
  and declined: leaving the journal and the heartbeat behind splits
  the state family across two trees for no gain.
- **Optional or a required mount?** Optional: a `WORK_DIR`
  environment variable (config.json key mirrors it, like every other
  knob) that **defaults to `OUTPUT_DIR`** — a deployment that sets
  nothing is byte-identical to v1.1.0, sidecars next to outputs and
  all. The "required new mount" variant was declined: it would break
  every existing compose file for a benefit only some deployments
  want.
- **What happens to state already sitting next to outputs when
  relocation first activates?** **One-time migration at startup.**
  Held flags and failure budgets live in those sidecars — ignoring
  them would silently drop operator commands — so the startup that
  first sees `WORK_DIR` active walks the output tree and moves every
  legacy state file into the work root, logging what it moved.

## The mechanism

The work root mirrors the output tree's structure: a sidecar for
`/output/Movies/Night.m4v` lives at
`<work>/Movies/Night.m4v.failed`, its parent directories created on
write (the guarantee `state.Save` has owned since the nested-sidecar
soak fix). The re-rooting is a `Paths` derivation —
`Paths.Sidecar(final)` — so the planner, the census, the four API
command handlers, and the worker all inherit it from the same
instance; `state.SidecarPath` stays as the primitive for the
identity case, byte-identical when no work root is configured. This
is exactly the fan-out ADR 0010's `Paths` consolidation was built
to absorb: five callers, one type.

The journal keys never change — entries are keyed by final output
path in memory — only the file moves, from
`<output>/.history.jsonl` to `<work>/.history.jsonl`. The heartbeat
and the census marker follow. The Docker healthcheck must follow
too: it greps the heartbeat file, so the compose example points it
at `${WORK_DIR:-/output}/.heartbeat`.

**Migration** (`adoptWorkRoot`, run at startup when a work root is
first active): copy-by-content into the work tree, then remove the
legacy file — deliberately not a rename, because `WORK_DIR` may be
its own mount and `rename(2)` does not cross filesystems. In order:

- sidecars: walk the output tree for `*.failed`, load each through
  `state`, save it re-rooted, remove the legacy file — the census
  marker's lesson applied (fresh trees lack mirrored subdirectories;
  `state.Save` creates them);
- the journal: moved whole if the work-side file is absent;
- the census marker: moved if the work-side marker is absent (a
  present work-side marker wins — the census already ran under
  relocation);
- `.processing` contents: moved tree-shaped (stale partials are
  dead weight — each job removes its own before encoding — but they
  do not belong in the output tree either).

Idempotent by construction: a second startup with the same config
finds nothing legacy. A work root nested inside the output tree is
legal but skipped by the walk, so the migration never doubles a
path onto itself.

## Considered Options

- **Move only `.processing` and sidecars** (the issue's literal
  scope) — declined: half-relocated state is two trees to reason
  about; the journal especially, whose absence silently re-encodes
  a whole library.
- **Required new mount** — declined: breaking-change compose churn
  for an option.
- **Read legacy state in place, forever** — declined: two locations
  for the same record, with no moment at which the old one stops
  being authoritative. One-time migration has a clean end state.
- **Rename-based migration** — rejected on a fact: `rename(2)`
  fails `EXDEV` across mounts, and a separate work-root mount is
  the configuration the option exists for. Copy-then-remove is
  mount-agnostic.

## Consequences

- README gains a *Work root* section; the compose example's
  healthcheck and environment list gain the interpolatable
  `WORK_DIR` form; `.env.example` documents the knob (it is an env
  var — unlike the mapping, a scalar fits).
- GLOSSARY gains *Work root*.
- A new process-level smoke, `scripts/smoke-work-root.sh`: a legacy
  deployment accrues state next to outputs, `WORK_DIR` activates,
  startup migrates it (a planted **held** sidecar survives the move
  and restores as held after a restart — the load-bearing
  durability), the output tree ends up containing only outputs, and
  the journal skip holds at its new home.
- `buildVersion` bumps so the soak identifies the build.
