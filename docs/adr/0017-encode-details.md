# Encode details: the how-and-why of every completion, on demand

Issue #65: "we should save the parameters used to encode the file,
based on the business logic we used to decide how to transcode ...
and some indication of why each was chosen." The Selection already
carries the why — `AudioDecision.Reason` (English audio, or the
no-English fallback warning) and the subtitle mode (forced, full
English, Foreign Audio Scan) — and every encode's Result carries
the Decision back. What never existed was the persistence and the
display: the journal entry recorded only the fingerprint and the
duration, and Recent completions offered Re-encode and nothing
else.

## The questions, answered by the operator (2026-12-14)

- **What gets recorded?** **The Selection with its reasons, plus
  the exact HandBrakeCLI invocation.** The args ARE the parameters
  — the full command line the encode ran with, the preset's flags
  included — and the per-track reasons ride the Decision that the
  encoder already returns. The journal stays lean; old entries
  show "not recorded (predates this build)" per the DurationMs
  additive-field precedent. The flood-never-accumulated stance
  (ADR 0001: HandBrake's progress stream is never stored) is
  preserved — no CLI output is kept.
- **The button?** **"Details"** — accurate for the scope: the
  how-and-why of the encode, not logs.

## The mechanism

The journal entry gains two additive fields: `selection` (audio
track, language, reason and warning detail; subtitle mode, track,
language, title; the English-audio flag) and `cli_args` (the exact
argument vector). The journal owns the schema as its own record
type — the durable store keeps no dependency on the policy
package, and the JSONL stays self-describing. The encoder's Result
gains the args alongside the Decision it already carries; runJob
stamps both into the completion record at success. A re-encode
rewrites the entry with the fresh Selection, as it already
supersedes every other field.

Recent completions gains a **Details** button per row. The entry
data is already client-side — the page keeps the last history
response and the button identifies its entry by output path — so
the modal opens from what is on screen, no new route. The modal
never navigates away (the issue's requirement): the Selection's
why in prose, the exact command line in monospace, the completion
time, duration, and witnessed-or-inferred status. The
press-aware, diff-skipped rendering never touches the modal — it
renders once on open, like the command buttons it sits beside.

Old completions — entries predating the fields — show "parameters
not recorded (predates this build)" rather than a lie, the
DurationMs-unknown precedent.

## Considered Options

- **Bounded or full CLI output storage** — declined: the exact
  invocation is the operator-actionable record (it can be re-run
  by hand); HandBrake's output adds noise at real per-entry cost,
  and full storage would reverse the flood-never-accumulated
  stance ADR 0001 recorded.
- **A separate detail store keyed by output path** — declined: the
  journal already is the completion record, additive fields ride
  it (DurationMs precedent), and a second store is a second thing
  to keep in sync — the exact duplication ADR 0016 declined
  twice over.
- **A new per-file API route** — declined: the entry rides
  /api/history already; the modal reads the client-side copy.

## Consequences

- Recent completions gains the Details button and the modal;
  README's dashboard section documents it.
- The journal's additive-field discipline continues: pre-field
  lines parse unchanged, the torn-tail tolerance is untouched.
- Gate additions: the additive round-trip, the Result's args
  capture, the runJob end-to-end entry, the served fields, and
  the page's modal surface — pinned structurally, with the
  standing #26/#27 acknowledgment that the modal's real feel is
  the operator's soak.
- Ledger row 17 opened; buildVersion bumps so the soak identifies
  the build.
