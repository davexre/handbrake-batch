# handbrake-batch

Go daemon (`watcher/`) that watches an input tree, encodes new or
changed media with HandBrakeCLI, and publishes `.m4v` outputs to a
mirrored output tree.

## Cold start order

1. `docs/workstreams.md` — the status ledger: what each workstream
   delivered, what is in flight, what comes next.
2. `GLOSSARY.md` — the vocabulary; write in these terms (Selection,
   Skip, Journal, Sidecar, Parked, Re-arm).
3. `docs/adr/` — every decision with its rationale. Read before
   deciding anything; a new decision lands as a new ADR.
4. `README.md` — the behavior contract and the env/config surface.

## How this repo works

- Main is protected: every change — including docs-only bookkeeping —
  lands via a short-lived branch and a pull request. Do not push to
  main directly, even though the token can bypass the rule; the PR is
  the review record, and the bypass is a footgun, not a permission.
- Decisions are ADRs, one per workstream; workstream status lives in
  `docs/workstreams.md`. When a decision is missing, surface the open
  list there and ask the operator.
- Unsequenced future-work ideas are parked as GitHub Issues labeled
  `parking-lot` — check `gh issue list --label parking-lot` whenever
  new work is proposed or sequenced. Recording an idea means capturing
  its motivation and today's open questions; the answers are operator
  decisions, never a silent guess. Sequencing an item starts a
  workstream (new ledger row + ADR) and closes the issue.
- Commits are atomic, and the commit body carries design rationale —
  it is the recovery path for the next cold start.
- Behavior changes land with their README updates and a `buildVersion`
  bump in `cmd/watcher/main.go`, so `docker compose logs` identifies
  the running build.
- Cross-boundary drift is the historic disease (ADR 0001's motivation):
  a derivation shared by two callers lives in one place
  (`discovery.OutputName` is the pattern).

## Verification culture

- Ports of existing behavior are characterization-first: pin the old
  behavior with a golden oracle before writing the port
  (`watcher/internal/selection/golden_test.go` is the surviving
  example).
- New code gets unit tests plus fake-binary integration tests (the
  `writeScript` pattern in `encode_test.go` and
  `cmd/watcher/main_test.go`).
- Process-level checks follow `scripts/smoke-durable-state.sh`: the
  real binary, fake HandBrakeCLI/ffprobe, fresh processes per phase.
- An operator soak on real files is the gate before a workstream
  merges.
