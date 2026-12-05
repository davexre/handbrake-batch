# Startup skip: ignore the tree that's already there

Issue #38: a deployment can start with an input tree that is already
full — files processed long ago, files never processed at all — and
reprocessing the whole tree on first contact would be wasteful. The
operator asked for an option: "ignore existing files on first
startup", with the skipped files visible in the dashboard (their
suggested treatment: like the parked/error rows, but blue, marked
"skipped at startup").

## The questions, answered by the operator (2026-12-05)

- **What is the durable record of a startup skip?** A **sidecar**,
  carrying a new `startup_skipped` status — the same file that
  already carries failure budgets and holds, additive like `held`
  (ADR 0004's pattern: one sidecar per output, the record names its
  own kind). Journaling the skip as a completion was considered and
  **rejected on evidence**: the journal's skip oracle only consults
  entries whose output exists, so an entry for a never-encoded file
  is inert machinery — and it would put "completions" in the history
  with no file behind them, fabricating exactly the evidence the
  oracle is built to trust. The sidecar does the durability by
  itself.
- **What does the census honor?** Everything durable: held sidecars
  restore held (an operator command outranks any scan), unspent
  failure sidecars re-queue ("re-queue things that were queued"),
  journal and inferred skips stay their own thing — no work was
  going to happen. Only files that would **start work** at startup
  (fresh, or changed-before-startup journal mismatches) get the
  startup-skip sidecar.
- **First startup of what?** The first startup with the option
  **active** — a deployment that predates the option can still adopt
  it. A marker in the output tree records that the census ran;
  later restarts behave normally with the sidecar doing the durable
  work. ("Every startup" was offered and declined.)
- **Name.** `SKIP_EXISTING_ON_START` (default off). GLOSSARY: Startup
  skip.

## The census

`SKIP_EXISTING_ON_START=1` at a startup whose marker is absent runs
one census over the initial tree walk (the poller's existing
`ScanExisting`): for each file present, the planner classifies —

- held sidecar, failure sidecar, journal skip, inferred completion →
  **defer** to the normal stability flow, which restores or skips
  exactly as it does today; the census leaves no trace;
- anything else — no durable state, no journaled completion — →
  **mark**: write a `startup_skipped` sidecar and restore the job as
  startup-skipped (the blue list, never encoded, re-armable).

When the walk completes the marker is written (`<output>/
.startup-skip.done`), so the census is once per option activation,
not once per restart. Deferral is what keeps the census honest: it
never double-counts the skip oracle's telemetry and never writes
over evidence-backed state.

## Considered Options

- **Journal the skip as an inferred completion** — rejected (see
  above): inert to the oracle, misleading in history.
- **Session-only skip list** — rejected: not durable; turning the
  option off would dump the whole tree into the queue at the next
  restart, and restarts would re-evaluate a tree the operator had
  already passed over.
- **Suppress held and parked restores at census** — rejected: a
  hold is "do not encode this until I say" (ADR 0004); a scan option
  may not eat an operator command.
- **Skip on every startup** — rejected by the operator: files
  arriving during downtime would be skipped forever under that
  rule; the marker makes the census a one-time act instead.

## Consequences

- The planner's restore order gains one branch, above the journal
  oracle: re-arm mark → held sidecar → **startup-skip sidecar** →
  journal/inferred → re-arm → failure sidecar → fresh. A source
  change re-arms a startup-skipped file exactly like a parked one
  (the re-arm clears the sidecar), so "only handle files that change
  after we start up" holds by construction; the dashboard's Re-arm
  releases one deliberately.
- The queue carries the startup-skip as a parked-class job with a
  flag (the parked family's pattern — held rides it the same way);
  the HTTP snapshot splits it into its own `startup_skipped` list
  and count, and the dashboard renders it in its own section, blue.
- The sharp edge is documented in the README: files that arrive while
  the watcher is down are present at the next startup — but the
  census has already run, so they are processed normally; only the
  one-time census passes over files.
- The `skipped` counter stays the oracle's own telemetry — census
  marking never touches it; startup skips have their own count.
- The marker file joins the output tree's state family
  (`.history.jsonl`, `.heartbeat`, sidecars): durable, tiny, human-
  readable. Deleting it re-arms the census deliberately.
- `buildVersion` bumps so the soak identifies the build.
