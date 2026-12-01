# Dashboard and HTTP API over durable state

The watcher's only interface today is logs and the filesystem. Workstream 3
gives it an operator surface — an HTTP API and a single dashboard page for
the queue — and it lands after ADR 0002 on purpose: the dashboard reads
state that is durable by design (sidecars, journal, parked budgets), so what
it shows survives restarts instead of silently resetting. The Glossary's
operator commands get their transport here too: Pause (workers finish
in-flight encodes, then nothing new starts until resumed; not remembered
across restarts), Cancel (an in-flight encode becomes Parked with attempts
preserved, re-armable), and Re-encode (a completed job re-enqueued by
operator command, producing a fresh encode that replaces its existing
output). The `encodeInFlight` entries in `cmd/watcher/main.go` — progress,
cancel, output paths — were built for this surface and now get a reader.

The open questions from the workstream ledger, answered:

- **HTTP surface** — stdlib `net/http`, no router dependency: the route
  count is single digits. The `go.mod` directive bumps from 1.20 (the
  image already builds on Go 1.24) to unlock ServeMux method+pattern
  routing.
- **Live progress** — Server-Sent Events. The stream only flows
  server→client, SSE is an `http.Flusher` away in the stdlib, and
  EventSource reconnects by itself.
- **Auth** — none. This is a LAN-only media server; the network is the
  trust boundary, recorded here. If exposure ever widens, a token is an
  additive env var, not a workstream.
- **Metrics** — counts (queued / running / parked / skipped) plus per-job
  encode durations and a rolling average. The journal gains one additive
  duration field stamped at encode time; pre-existing entries read as
  zero and need no migration. fps/ETA stay uncaptured — the progress
  regex keeps extracting percent only.
- **Port** — `docker-compose.yml` publishes `"${API_PORT:-8080}:8080"`;
  `API_PORT` joins the README config table.
- **Read surface** — on the owning packages: `queue` grows a snapshot
  method, `journal` grows enumeration, and the in-flight map is promoted
  out of `cmd/watcher` into a small shared type that main writes and the
  API reads. One derivation, one home (the ADR 0001 rule).
- **Frontend** — one static page embedded via `go:embed` and served at
  `/`. No node toolchain, no build stage, no second artifact.

## Considered Options

- **A router (chi, echo)**: a middleware ecosystem for a single-digit
  route count, plus a dependency to track against the watcher's Go
  version.
- **Polling**: simplest, but the dashboard refetches on a timer — progress
  moves in interval steps and the snapshot endpoint accrues churn it was
  not designed for.
- **WebSocket**: bidirectional machinery — dependency, upgrade, ping
  lifecycle — to carry a stream that only flows one way.
- **Token auth (optional or mandatory)**: defends a port this decision
  keeps on the LAN anyway, and costs configuration before the first
  dashboard can open.
- **Counts-only metrics**: the literal "basic metrics", but a transcoder
  dashboard's first question is how long encodes take, and the journal
  already stamps `completed_at` — the marginal cost is one field. The
  richer cut (live fps/ETA) was declined too: it widens a pinned parsing
  contract for numbers the dashboard does not need.
- **Fixed or unpublished port**: a literal `8080:8080` assumes no host
  collides on 8080; leaving the port unpublished makes the dashboard
  unreachable out of the box and defeats the workstream.
- **A read-model package** (queue + journal + in-flight behind one
  interface): a single import for handlers, but a second owner that knows
  all three stores — the aggregation seam where drift starts.
- **Handlers reaching into package internals** from `cmd/watcher`: the
  fastest path, and the exact cross-boundary disease ADR 0001 exists to
  kill.
- **Mounted UI files**: editable without a rebuild, but the page drifts
  from the API it calls. **An SPA with build tooling**: richest UI, but
  the repo gains a node toolchain for one dashboard. Embedding keeps UI
  and API one deployable version — `buildVersion` identifies both.

## Consequences

- The container publishes a port for the first time, and Docker binds
  published ports on all interfaces by default — the LAN-only assumption
  is the trust model, documented in the README so widening exposure is a
  knowing act.
- The journal schema grows additively: old entries read with zero
  duration, and the dashboard shows them as unknown rather than wrong.
- The in-flight map leaves `cmd/watcher`: cancel, output paths, and
  progress become a small owned type. main.go keeps writing it and gets
  thinner, not thicker.
- SSE is a goroutine per connected dashboard fanning out per-job
  progress; encode behavior must be identical with zero clients
  connected. The API is an observer with commands attached — never on
  the encode path, and its failures (port conflict, client bugs) log
  without touching encodes.
- Cancel, Re-encode, and Pause become real API commands with queue
  semantics already fixed by the Glossary — including Pause's
  no-persistence-across-restarts behavior.
- Verification follows the repo pattern: fake-binary integration tests
  for the API, plus a process-level smoke phase that curls a running
  watcher.
- Out of scope, still unsequenced: Plex/Jellyfin rescan notifications,
  metadata lookup, per-content-type preset routing.
