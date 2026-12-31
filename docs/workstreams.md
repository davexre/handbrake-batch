# Workstream ledger

Where the multi-workstream arc stands. Each workstream lands as one PR
against main, gated by an operator soak on real files; its decision
record is an ADR in docs/adr/; its vocabulary is GLOSSARY.md. Read this
before planning anything — it is the status source of truth.

| # | Workstream | Decision record | PR | Status |
|---|------------|-----------------|-----|--------|
| 1 | Absorb hbbatch into the Go watcher — behavior-preserving port, verified against a bash oracle | [ADR 0001](adr/0001-absorb-hbbatch-into-watcher.md) | #6 | Merged 2026-12-01 |
| 2 | Durable state — `.failed` sidecars + JSONL completion journal (skip oracle, inferred-completion bootstrap, re-arm fix) | [ADR 0002](adr/0002-sidecars-and-journal-state-model.md) | #7, #8 | Merged 2026-12-01 |
| 3 | Web UI / HTTP API — queue dashboard + basic metrics | [ADR 0003](adr/0003-dashboard-and-http-api.md) | #14 | Merged 2026-12-01 |
| 4 | Queue control — Hold a queued job + manual ordering over a FIFO base (issues #9, #10) | [ADR 0004](adr/0004-queue-control.md) | #29 | Merged 2026-12-03 |
| 5 | Release process — gated tags, generated changelog (issue #20) | [ADR 0005](adr/0005-release-process.md) | #29 | Merged 2026-12-03 |
| 6 | Default preset — our own file, ReBurn's parameters (issue #21) | [ADR 0006](adr/0006-default-preset.md) | #33 | Merged 2026-12-03 |
| 7 | Docker Hub publishing on release tags (issue #19; sub-issues #30–#32) | [ADR 0007](adr/0007-docker-hub-publishing.md) | #34 | Merged 2026-12-03; first fire at v1.0.0 proved the pipeline (guard fired on unprovisioned secrets, provisioned, re-run published davexre/handbrake-batch:v1.0.0 + :latest) |
| 8 | Two-slot audio contract enforced — the preset's audio slots translated to CLI flags (issue #36) | [ADR 0008](adr/0008-audio-slot-cli-translation.md) | #37 | Merged 2026-12-05; the soak's mediainfo confirmed the contract on real files (EAC3/Atmos passthrough + AAC pair) — files encoded by the old pipeline keep their two-AAC layout until re-encoded by hand |
| 9 | Startup skip — ignore the tree present at the option's first activation, durably (issue #38) | [ADR 0009](adr/0009-startup-skip.md) | #39 | Merged 2026-12-05; the real soak caught the nested-sidecar blind spot before merge — state.Save owns sidecar parent directories now |
| 10 | Output mapping — ordered regex rules rewrite input-relative paths into a differently-structured output tree (issue #40) | [ADR 0010](adr/0010-output-mapping.md) | #45 | Merged 2026-12-09; the soak confirmed the mapped deployment on real files — outputs in the rewritten tree, unmatched paths mirroring, restart skips holding at the mapped finals |
| 11 | Work root — `.processing`, sidecars, journal, heartbeat, and census marker relocate under one optional `WORK_DIR`, migrated at first activation (issue #41) | [ADR 0011](adr/0011-state-relocation-work-root.md) | #46 | Merged 2026-12-09; the real soak caught the drained legacy staging skeleton before merge — adoption removes the drained tree bottom-up now, and the fix self-heals an existing leftover at the next restart |
| 12 | Versioning standard — breaking defined as behavior-changed-without-action; removed surfaces owe one warning release (issue #44) | [ADR 0012](adr/0012-versioning-standard.md) | #48 | Merged 2026-12-10; its first application rides in the same cycle — v1.3.0 re-homes + warns, and v2.0.0 is the planned removal event |
| 13 | Config surface — config.json owns every behavioral knob; env keeps only what the orchestrator needs to wire the container; moved env forms deprecated until v2.0 (issue #43) | [ADR 0013](adr/0013-config-surface.md) | #49 | Merged 2026-12-10; the milestone title's "1.3 (or 2.x or...?)" resolves as both — env forms still work and warn this release, and the v2.0 removal is parked as its own future event (the smoke set models the surface with zero deprecation warnings) |
| 14 | Path surface — INPUT_DIR/OUTPUT_DIR become config.json keys, CONFIG_DIR hardcodes to /config, WORK_DIR stays env, and a phantom input refuses to start (the v1.3.0 soak's finding) | [ADR 0014](adr/0014-path-surface.md) | #53 | Merged 2026-12-11; the smoke migration caught the -config-dir flag landing after Load — too late for the JSON lookup it exists for — and the LoadFrom seam is now the regression proof; the operator's slimmed compose (no path env at all) is the model deployment: zero deprecation lines, census armed, healthcheck green at the work root |
| 15 | Dashboard usability — the completions table above the startup skips, one header filter narrowing every section, and every section an independently scrolling pane with a sticky heading (issues #55, #56, #57) | [ADR 0015](adr/0015-dashboard-usability.md) | #60 | Merged 2026-12-12; the soak confirmed search perfect (titles-only, instant on every section — the 30-second history lag was the real bug behind "what does it match"), while the scrollbar affordance failed twice — Chromium's overlay mode ignores the old webkit recipe, and a drawn bar glued itself to the scrolling content — so native bars were accepted deliberately, the closed lesson ADR 0015 records |
| 16 | Moved completions — a journal vouch matching the source counts as complete even when the encoded file has moved on; JOURNAL_VOUCH, defaulting on, is the escape hatch (issue #62) | [ADR 0016](adr/0016-moved-completions.md) | #63 | Merged 2026-12-12; the journal-first order also fixed the latent wart — a changed source with a moved output used to replay the old source's failure budget against the new file — and the durable-state smoke's run 5 drives the whole scenario: encode, move the output away, restart, moved-on skip, zero encodes |
| 17 | Encode details — the Selection with its reasons plus the exact CLI invocation ride each journal entry; Recent completions gains a per-row Details modal (issue #65) | [ADR 0017](adr/0017-encode-details.md) | #66 | Merged 2026-12-14; additive at every layer per the DurationMs precedent — legacy entries parse without phantom fields (pinned), pre-field completions read "parameters not recorded" honestly, and the smoke serves both the golden Selection's reasons and the exact invocation from a real encode |
| 18 | Per-encode overrides — one-shot subtitle/audio overrides ride the re-encode command; a native-details options menu on each completions row (issue #68) | [ADR 0018](adr/0018-per-encode-overrides.md) | #69 | In flight |
| 19 | Alpha buckets — the {{alpha}} token in a mapping rule's replace expands per file to the title's letter bucket, with a configurable ignore-prefix list (issue #70) | [ADR 0019](adr/0019-alpha-buckets.md) | #71 | In flight |
| 20 | Title tag — every encode's command line sets the Title tag to the saved name, so metadata can't contradict the library (issue #72) | [ADR 0020](adr/0020-title-tag.md) | #73 | In flight |

Unsequenced future-work ideas live in GitHub Issues, labeled
[`parking-lot`](https://github.com/davexre/handbrake-batch/issues?q=is%3Aissue+is%3Aopen+label%3Aparking-lot)
(the README's Roadmap section points here too — this file never keeps
its own copy of the list). A workstream starts when the operator
sequences an item out of the parking lot.

## Workstream 3: decisions

The open questions were answered by the operator on 2026-12-01 and are
recorded in [ADR 0003](adr/0003-dashboard-and-http-api.md): stdlib
net/http, SSE live progress, no auth (LAN-only trust model), counts +
encode durations as the metrics, `ports: "${API_PORT:-8080}:8080"`, the
read surface on the owning packages, and an embedded static page. Already
decided going in: the dashboard's commands are Pause (not remembered
across restarts), Cancel, and Re-encode (GLOSSARY), and it reads state
that is durable by design — ADR 0002 was its prerequisite.

## Workstream 4: decisions

The open questions from the sequenced issues (#9, #10) were answered by
the operator on 2026-12-01 and are recorded in
[ADR 0004](adr/0004-queue-control.md): Hold outlasts restarts and blocks
re-arm — the sidecar gains a `held` flag and ADR 0002's restore rule
gains a held branch (held restores as parked regardless of budget); held
jobs show in the parked list with "held by operator" and release via the
existing Re-arm; the queue becomes FIFO by age (Dequeue is map-random
today); manual ordering ships as up/down buttons over a reorder command;
order is session-scoped; fresh cycles append at the end. Design notes
live in the closed issues #9 and #10.

## Workstream 5: decisions

The open questions for the release process (sequenced from issue #20)
were answered by the operator on 2026-12-03 and are recorded in
[ADR 0005](adr/0005-release-process.md): a release is a gated tag —
`scripts/release.sh <version>` refuses anything but a clean `main` and
runs the full suite (tests + both smokes) before cutting the annotated
semver tag; the changelog section is generated from commit bodies since
the last tag, grouped by issue ref; the tag and the `buildVersion`
date-string stay distinct identities, tied by the changelog; and the
first release is v1.0.0 from `main` once `queue-control` merges, with
the semver policy stated in the README. Docker Hub publishing is
deliberately out of scope — issue #19 consumes this process.
