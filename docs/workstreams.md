# Workstream ledger

Where the multi-workstream arc stands. Each workstream lands as one PR
against main, gated by an operator soak on real files; its decision
record is an ADR in docs/adr/; its vocabulary is GLOSSARY.md. Read this
before planning anything — it is the status source of truth.

| # | Workstream | Decision record | PR | Status |
|---|------------|-----------------|-----|--------|
| 1 | Absorb hbbatch into the Go watcher — behavior-preserving port, verified against a bash oracle | [ADR 0001](adr/0001-absorb-hbbatch-into-watcher.md) | #6 | Merged 2026-12-01 |
| 2 | Durable state — `.failed` sidecars + JSONL completion journal (skip oracle, inferred-completion bootstrap, re-arm fix) | [ADR 0002](adr/0002-sidecars-and-journal-state-model.md) | #7 | Complete on branch `durable-state`; awaiting operator soak, then merge |
| 3 | Web UI / HTTP API — queue dashboard + basic metrics | to be recorded as ADR 0003 (open decisions below) | — | Not started |

Roadmap items beyond workstream 3 (README "Roadmap") are unsequenced:
Plex/Jellyfin rescan notifications, metadata lookup / renaming,
per-content-type preset routing.

## Workstream 3: open decisions

Answer before planning; record the answers as ADR 0003. A missing
decision is a question to ask the operator, never a silent guess.

- **HTTP surface** — stdlib `net/http`, or a router (chi / echo)?
- **Dashboard transport** for live encode progress — polling, SSE, or
  WebSocket?
- **Auth** — none (LAN-only media server), or a token?
- **"Basic metrics"** — counts only (queued / running / parked /
  skipped), or timings as well?
- **Port exposure** — the container currently publishes nothing; where
  does the API surface land in `docker-compose.yml`?
- **Read surface to build** — the queue has no snapshot API, the journal
  has no enumeration, and live progress sits in a private map in
  `cmd/watcher/main.go` (the `encodeInFlight` entry — `progress`,
  `cancel`, output paths — was built for the dashboard). The UI
  workstream adds these; decide whether they live on the packages or
  behind a new one.
- **Already decided** — Pause is not remembered across restarts
  (GLOSSARY); the dashboard reads state that is durable by design
  (ADR 0002 was its prerequisite — the state model that motivated it).
