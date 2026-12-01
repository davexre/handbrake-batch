# Queue control: hold and operator ordering

Both ideas came out of the dashboard soak and share one surface — the
queue's semantics and its operator commands — so they sequence as one
workstream. Hold answers "I see something about to encode and I do not
want it to": take a pending job out of the encode path, park it, and
keep it parked until the operator says otherwise. Manual ordering
answers "which one encodes next": with `MAX_JOBS=1` (the default) the
order is the main scheduling lever, and today the queue has none at all
— `Dequeue` walks a Go map, so which pending job leaves next is
effectively arbitrary even while the dashboard displays queued jobs
oldest-first, an order the queue does not actually honor.

The open questions from the sequenced issues (#9, #10), answered:

- **Hold × restarts — it outlasts them.** A hold is deliberate
  exclusion; silently resuming after a restart would be a footgun. The
  `.failed` sidecar gains an additive `held` flag, and the restart
  restore rule gains a held branch: **held jobs restore as parked
  regardless of their attempt budget.** This amends ADR 0002's "an
  unspent budget resumes retrying" rule — held is the stated exception.
- **Hold presentation — the parked list.** Held jobs appear alongside
  genuinely failed ones with `held by operator` as the reason; the
  existing Re-arm button releases them. No new section, no new frame
  field.
- **Hold × source change — it blocks re-arm.** A changed source (e.g. a
  Sonarr quality upgrade) does NOT release a hold: the re-arm path keeps
  a held job parked and the sidecar survives. Only an explicit Re-arm
  releases. This is the deliberate split from Cancel — Cancel is "stop
  this run" and re-arms on its own (source change, restart with budget
  remaining); Hold is "do not encode this until I say," gating exactly
  the surprises a hold exists for.
- **Base order — FIFO by age.** Dequeue honors enqueue time: the
  deterministic prerequisite for any reordering, and the queue finally
  behaves the way the dashboard already displays it. A behavior change
  in its own right.
- **Ordering UI — up/down buttons in v1.** Per-row controls posting a
  reorder command; the Apple-style drag handle joins later on the same
  command with no API change.
- **Order persistence — session-scoped.** A restart returns to FIFO by
  age, documented like Pause's not-remembered contract. Queue state is
  memory-only by design; durable priority would need a sidecar rider
  and jobs are re-discovered at startup anyway.
- **Fresh cycles — append.** Re-armed jobs and new discoveries land at
  the back; a manual position applies only to what is queued right
  now.

## Considered Options

- **Hold like Cancel (resumes after restart)**: zero schema change, but
  a hold that silently expires on restart is precisely the surprise the
  operator is trying to prevent.
- **A separate Held section on the dashboard**: clearer intent at a
  glance, but a second parked-shaped list with its own release button;
  the reason string carries the intent and the parked list already
  re-arms.
- **Re-arm on change for held jobs** (consistent with Parked and
  Cancel): rejected — a changed source is exactly the event the
  operator wants gated, and "until I say" must mean something.
- **Priority-only base order** (no implicit order until the operator
  positions jobs): reordering chaos — most jobs would never be touched,
  and FIFO finally matches the displayed order for free.
- **Drag handle in v1**: more page code for the same server command;
  buttons are the accessible fallback the handle would need anyway.
- **Durable priority riding the sidecar**: survives restarts, but
  jobs are re-discovered at startup, so priority attaches to the
  source rather than the queue entry — a new durable concept for a
  convenience feature; age order is the honest post-restart default.
- **Re-armed jobs keep their manual position**: turns positions into
  per-source memory; append keeps "order" meaning the arrangement of
  what is queued now.

## Consequences

- The sidecar schema grows additively (`held`, omitted when false —
  pre-existing sidecars read as unheld, no migration). ADR 0002's
  restore rule is amended, not replaced: unspent budgets still resume,
  held jobs do not; the README states the amended rule where it states
  the original.
- The planner's re-arm branch gains a held guard: a change mark or
  fingerprint mismatch on a held source does not re-enqueue or clear
  the sidecar. Release is the Re-arm command — which itself must clear
  the held flag, since it is also the release path.
- Dequeue becomes FIFO by age: a behavior change landing with its
  README update and `buildVersion` bump, pinned by tests that today
  would fail (map iteration order is not a contract).
- The queue tracks an explicit pending sequence internally; manual
  positions are deltas on it. Restart forgets positions by design.
- API surface grows by two commands (hold, reorder); the frame grows
  nothing new — held rides the parked reason, ordering rides the queued
  list the page already renders in sequence.
- Vocabulary lands with implementation: **Hold** in GLOSSARY, distinct
  from Parked (a budget state) and Cancel (a run stop). The
  hold-blocks-re-arm contract is part of the term.
- Verification follows the repo pattern: queue unit tests for FIFO and
  the held restore paths, fake-binary integration for hold/re-arm, and
  a smoke phase driving hold → source change → still held → re-arm →
  encodes, plus a reorder via the API.
