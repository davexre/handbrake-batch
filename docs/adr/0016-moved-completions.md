# Moved completions: the journal vouches without the output

Issue #62: the operator's tooling moves finished encodes out of the
output tree after they publish. The skip oracle went blind — its
rule requires the output file to exist before consulting the
journal — so a discovered source whose encoded file had moved on
classified as fresh work and re-encoded, hours per file, forever.

## The questions, answered by the operator (2026-12-12)

- **Always-on or opt-in?** **Opt-in, defaulting on**: a config.json
  knob arms the rule, defaulting to the new behavior — the
  operator's deployments move files by design, so the rule they
  need should not wait for a flag. The knob exists as the escape
  hatch for deployments that want the old semantics (deleting an
  output to force a re-encode).
- **Mechanism?** **The journal rule, nothing new.** The journal
  already is the completion store — every witnessed entry carries
  the fingerprint and the duration, and the Recent completions list
  is journal-driven, so moved files already show there. The
  sketched alternatives (a small database, post-processing
  sidecars) would add machinery duplicating what ADR 0002 built.
  The change is the oracle's derivation order: **a journal entry
  that matches the source's fingerprint vouches completion
  regardless of the output file's presence.**
- **Telemetry?** **Same skipped counter, distinct log line** —
  "skip: journaled complete, the encoded file has moved on" — and
  the completions list as today. No new dashboard surface.

## The rule, precisely

`JOURNAL_VOUCH` (config.json-only, default on; a new knob gets no
deprecated env form — the v2.0 event removes those, and OUTPUT_MAPPINGS
already set the config.json-only precedent for new surface):

- journal entry matching the fingerprint + output present → skip,
  exactly as today;
- journal entry matching + **output absent** → skip: journaled
  complete, moved on — the rule this workstream exists for;
- journal entry **mismatching** + output absent → re-arm: fresh
  encode, fresh budget, stale failure records cleared. This also
  fixes a latent wart — the old flow never consulted the journal
  without the output, so a changed source with a moved-away output
  fell through to the failure-restore branch and replayed the OLD
  source's attempt budget against the NEW file;
- no journal entry + output absent → fresh, exactly as today (the
  inferred-completion bootstrap stays gated on the output's
  existence — nothing to infer without the file).

The deliberate re-do paths for a moved file are unchanged:
**Re-encode** (the journal identifies it — the command never needed
the output to exist) or **a source change** (fingerprint mismatch
re-arms). Deleting an output no longer forces a re-encode under the
default — that is the knob's off position.

## Versioning, at release time

The knob defaults on, which changes default behavior for every
upgrading deployment — ADR 0012's definition of breaking. The
release-time call therefore leans major, with a coupling stated up
front: the deprecation warnings already promise the env-form
removals "in v2.0," so a v2.0.0 cut wants #50 bundled, or the
messages age into lies. The operator picks the number at the cut,
per the standing latitude; this ADR names the considerations.

## Consequences

- GLOSSARY: Skip's definition loses its output-existence clause;
  a new term, **Moved completion**, names the state.
- README: the skip-check step, the durable-state section, and the
  config table gain the rule and the knob.
- config.example.json ships `JOURNAL_VOUCH: 1`; its copy-safe pin
  follows.
- The durable-state smoke gains a phase: encode, move the output
  away, restart — the moved-aware skip line fires, zero new
  encodes, and the completions list still shows the file.
- Ledger row 16 opened; buildVersion bumps so the soak identifies
  the build.
