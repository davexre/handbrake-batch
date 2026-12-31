# handbrake-batch

Watched-folder media transcoder for Linux media servers. A Go daemon watches an
input folder, transcodes new or changed `.mkv`/`.mp4`/`.m4v` files with
HandBrakeCLI, and publishes `.m4v` outputs to a separate output folder.

Designed to run as a Docker container on a media server. CPU-only by default;
optional GPU (VAAPI via `/dev/dri`) with a build arg.

## How it works

1. **Watch** — The Go watcher recursively scans the input folder for new or
   changed media files.
2. **Stability gate** — A file is only enqueued once its size and mtime are
   unchanged for `STABILITY_SECONDS` (default 60s), so in-progress copies are
   never picked up mid-write.
3. **Skip check** — The journal is consulted first (ADR 0016): a discovered file
   whose source size+mtime match its *witnessed* entry in the completion
   journal is counted as processed and skipped — including across restarts,
   **and even when the encoded file has moved on from its published path**
   (the default; `JOURNAL_VOUCH: 0` restores the old output-must-exist rule).
   A source that no longer matches its journal entry (e.g. a Sonarr quality
   upgrade, even one that landed while the watcher was down) is re-encoded
   with a fresh attempt budget — stale failure records cleared. Outputs that
   predate the journal get an *inferred completion* entry: skipped once,
   upgraded to a *witnessed completion* on their next encode. Moved files
   stay in the *Recent completions* list — it is journal-driven — and the
   deliberate re-do paths are unchanged: the Re-encode command, or a source
   change.
4. **Transcode** — Each file is probed with ffprobe and a Selection policy
   picks its audio and subtitle tracks (English audio preferred, forced
   subtitles burned, Foreign Audio Scan fallback); HandBrakeCLI then encodes
   it with the configured preset. The output's **Title tag is normalized to
   the saved name** (ADR 0020) — the embedded source title can't contradict
   the library's identity in Plex.
5. **Publish** — Encodes land in `<work>/.processing/…` and are moved into their
   final path — mirrored from the input tree's structure, or rewritten by the
   [output mapping](#output-mapping) — atomically, so consumers never see a
   partial file (a same-filesystem rename, or — when the work root is its own
   mount — a copy beside the final path followed by a rename within the
   destination's filesystem, which is still atomic).
6. **Failure handling** — Failed encodes get a `.failed` sidecar next to the
   *final* output path with attempt count and last error, exponential backoff
   (`2^attempt` minutes), and are parked after `MAX_ATTEMPTS` (default 5). A
   source file change re-arms a parked or failed job: fresh encode, fresh
   attempt budget, sidecar cleared.

## Startup skip

A deployment can point at an input tree that is already full. With
`SKIP_EXISTING_ON_START=1`, the startup that first sees the option
active runs a one-time census (ADR 0009): files already in the tree
are **durably recorded as skipped** and shown in the dashboard's blue
*Skipped at startup* section — never encoded, on this or any later
restart — while only files that arrive or change afterwards are
processed normally. A skipped file is released two ways: change its
source (a Sonarr upgrade re-arms it like any parked job), or press
Re-arm in the dashboard to encode it after all.

The census honors everything durable it finds: held jobs stay held,
unspent failure budgets re-queue, and files whose outputs are already
journaled keep their own skip — the census only marks files that
would otherwise have started work. It runs once per option
activation, recorded by a marker at `<output>/.startup-skip.done`
(or the [work root](#work-root)'s, when `WORK_DIR` is configured;
deleting the marker re-arms the census deliberately), so files that
arrive while the watcher is down are processed normally at the next
restart.

## Output mapping

By default the output tree mirrors the input tree: `/input/movies/Night.mkv`
publishes to `/output/movies/Night.m4v`. An optional ordered rule list
rewrites where files land (issue #40, ADR 0010). Rules live in
`/config/config.json` under `OUTPUT_MAPPINGS` — **config.json-only, no env
form** (a list doesn't fit an env var; this is that file's first structured
key) — and rewrite the **input-relative path**: first match wins, and a path
no rule matches mirrors unchanged.

```json
{
  "OUTPUT_MAPPINGS": [
    {"match": "^movies/", "replace": "Film Library/"},
    {"match": "^tv/", "replace": "TV Shows/"}
  ]
}
```

With those rules: `/input/movies/Night.mkv` → `/output/Film Library/Night.m4v`,
`/input/tv/Show/S01E01.mkv` → `/output/TV Shows/Show/S01E01.mkv`, and
`/input/misc/Clip.mkv` mirrors to `/output/misc/Clip.m4v`. Rules use Go
regexp semantics (`$1` captures expand), apply **before** the `.m4v`
extension swap — so directory-rewriting rules are the common case and no
rule can fight the extension contract — and are written against the
input-relative path, not the mount points, so the same file works wherever
the trees are mounted.

Guardrails:

- A rule that won't compile (or an empty `match`) **refuses startup**,
  naming the rule and pattern — the preset-gate precedent (ADR 0008):
  churning the queue against a config that cannot be honored is worse
  than refusing to start.
- A winning rule whose result would leave the output tree — empty,
  absolute, or climbing with `..` — is refused **per file**: the log
  names the file and the result, nothing is encoded, and the API commands
  answer 409. Static validation cannot foresee these (a `$1` capture can
  build any path), so the guard runs where the file is classified.
- The journal, the `.failed` sidecars, and the census marks all key on
  the **mapped** path — they follow the rules with no separate
  configuration.

Two sharp edges to know before writing rules:

- **Two sources must never map onto one output path.** The journal keys
  on the output path, so each rediscovery of the "loser" mismatches its
  fingerprint and re-encodes — the pair re-encodes each other forever.
- **Adopting rules on an existing library moves where outputs are
  expected.** Outputs left at the old mirrored paths are invisible to
  the skip oracle, so their sources re-encode under the new structure.
  Pre-move the outputs to their mapped locations instead and the
  inferred-completion bootstrap adopts each one (skipped once, upgraded
  to a witnessed completion on its next encode).

## Work root

The output tree does not have to know the watcher exists. `WORK_DIR` (env or
`/config/config.json`, default `OUTPUT_DIR`) names a **work root** for
everything that is not an output (issue #41, ADR 0011): the `.processing`
staging tree, `.failed` sidecars, the completion journal, the heartbeat, and
the startup-skip marker — all mirroring the output tree's structure, so the
sidecar for `/output/Movies/Night.m4v` lives at
`<work>/Movies/Night.m4v.failed`.

```yaml
# In compose: a separate work mount, kept out of the published tree.
volumes:
  - /mnt/media/output:/output
  - /mnt/media/work:/work
environment:
  - WORK_DIR=/work
```

Unset, `WORK_DIR` means `OUTPUT_DIR` and the layout is exactly as before —
sidecars next to outputs. The startup that first sees a different work root
**migrates the legacy state once**: sidecars, journal, and census marker move
(copy-by-content, so the work root can be its own mount), staging partials
move, and the stale heartbeat is removed — the startup log reports what moved.
A work root nested inside the output tree is legal but skipped by the
migration walk, and a failure to move a file logs and leaves it in place.

Two deployment notes:

- The **healthcheck follows the heartbeat**: it greps
  `${WORK_DIR:-/output}/.heartbeat` (the compose example is already
  interpolatable) — point your own healthcheck at the work root once you set
  one.
- Nothing about the journal's *contents* changes — entries stay keyed by
  final output path; only the file's home moves.

## Durable state and restarts

Queue state survives container restarts (see `docs/adr/0002`):

unspent-budget rule: it restores
  as parked regardless of budget, and no re-arm releases it — only the
  dashboard's Re-arm command does.
- **Completions** live in the append-only JSONL journal — at
  `<work>/.history.jsonl` when a [work root](#work-root) is configured,
  `<output>/.history.jsonl` otherwise — capped at `HISTORY_MAX_ENTRIES` (default
  10,000; oldest entries pruned first). Each entry records the source's
  size+mtime at encode time — the fingerprint the skip check compares against.
- **Failures** live in per-output `.failed` sidecars — next to the output, or
  under the [work root](#work-root) when `WORK_DIR` is configured. On startup, every
  discovered file with a sidecar re-enters the queue with its attempt budget
  intact, or stays parked if the budget is spent. Backoff timers start fresh —
  a restart never leaves a job waiting out a backoff it already partially
  served, but it never wipes the budget either. A **held** sidecar
  (ADR 0004) is the one exception to the unspent-budget rule: it restores
  as parked regardless of budget, and no re-arm releases it — only the
  dashboard's Re-arm command does.
- **Skipped is not re-encoded**: after a restart, completed files are skipped
  by the journal check rather than re-encoded. Deleting the journal
  re-encodes everything (outputs are re-verified and re-journaled as
  witnessed completions).

## Web dashboard and HTTP API

The watcher serves a queue dashboard and a small HTTP API on `API_PORT`
(default 8080; see `docs/adr/0003`). **There is no authentication — this
is a LAN-only media server and the network is the trust boundary.** If
you publish the port beyond your LAN, do so knowingly (a reverse proxy
with auth, or firewall rules).

| Route | What it does |
|---|---|
| `GET /` | The dashboard: one embedded page, no build tooling |
| `GET /api/queue` | Queue snapshot: paused flag, counts (queued / running / awaiting / parked / startup-skipped / skipped), running jobs with live progress, sources awaiting stability — newly arrived and still copying, or changed since last seen — queued, parked, and startup-skipped jobs |
| `GET /api/progress` | The same snapshot streamed over Server-Sent Events, one frame per second |
| `GET /api/history?limit=20` | Recent completions from the journal with encode durations and their rolling average (limit capped at 100) — each entry carrying the Selection with its reasons and the exact CLI invocation (ADR 0017) |
| `POST /api/pause` / `POST /api/resume` | Queue commands: workers finish in-flight encodes, then start nothing new. Pause is **not** remembered across restarts |
| `POST /api/cancel` `{"source_path": "…"}` | Stop an in-flight encode: the job is parked with its attempt budget **preserved** (not spent, not reset) and re-armable |
| `POST /api/hold` `{"source_path": "…"}` | Park a queued job without encoding it — "held by operator". The hold outlasts restarts and **blocks re-arm** (a source change does not release it); only Re-arm does |
| `POST /api/reorder` `{"source_path": "…", "direction": "up"\|"down"\|"top"\|"bottom"}` | Move a queued job within — or to either end of — the FIFO order. The queue encodes oldest-first by default; manual order is forgotten on restart |
| `POST /api/rearm` `{"source_path": "…"}` | Re-arm a parked job: fresh encode, fresh budget, failure record cleared — for a held job this is the release |
| `POST /api/forget` `{"source_path": "…"}` | Drop a queued or parked job whose output already exists: the pending cycle is removed (nothing is deleted from disk), and the existing output stands as the completion — it will not encode again until the source changes. A held job leaves no sidecar, so it cannot resurrect after a restart |
| `POST /api/reencode` `{"output_path": "…"}` | Re-encode a completed job: the source must still exist; a fresh encode atomically replaces the existing output |

Command semantics follow `GLOSSARY.md`. A source inside its stability
window shows as **awaiting stability** — *still changing; will encode
once stable* — whether it is newly arrived and copying into the input
tree or changed since its last encode (e.g. a Sonarr quality upgrade,
possibly mid-encode); it is deliberately not counted as queued. A file
whose last change (its mtime) already predates the window is eligible
immediately — at startup, completed files never pass through the
section. Three restart notes: a cancelled job's *remaining*
budget is restored like any other failure state (ADR 0002) — an unspent
budget resumes retrying after a restart, a spent one stays parked; a
**held** job is the one exception (ADR 0004) — it restores as parked
regardless of its remaining budget, and a source change never releases
it, only Re-arm does; and the skipped count is process-lifetime
telemetry, so it resets on restart when the tree is re-evaluated.
Completions from before this build show their duration as *unknown*
(the journal entry predates the field).

The API is an observer: a port conflict or client bug logs a warning
and encoding continues unaffected, and the dashboard holds no state of
its own — it composes the queue, the journal, and the in-flight
tracker. The page itself is built for real libraries (ADR 0015):
every section scrolls independently with its heading pinned, a
title filter in the header narrows all sections at once (zero-match
sections hide while filtering; the counts stay true), and the
Recent completions table sits above the startup skips — the live
signal first. The filter matches titles only — never the
completion date, duration, or attempt counts — and narrows what is
on screen; it does not search the journal beyond the recent
completions shown. Each completions row also carries a **Details**
button (ADR 0017): a modal — never a page navigation — showing the
Selection's per-track reasons (why that audio track, why that
subtitle mode) and the exact HandBrakeCLI invocation the encode ran
with, re-runnable by hand. Completions from before this build show
*parameters not recorded* rather than a guess.

## Quick start

```bash
# 1. Clone and enter the directory.
cd handbrake-batch

# 2. Copy the env example and adjust paths if needed.
cp .env.example .env

# 3. Optional: place your own HandBrake preset JSON at
#    ./config/preset.json to pin or customize it. Without one, the
#    watcher uses the default preset baked into the image
#    ("handbrake-batch default" — same file as default-preset.json in
#    the repo, which you can copy as a starting point).

# 3b. Optional: to override any watcher knob, copy the example
#    config.json into your config mount — every value in it is the
#    baked-in default, so edit what you want, delete what you don't.
cp config.example.json ./config/config.json

# 4. Build and run.
docker compose up --build

# 5. Drop media files into ./input. Processed .m4v files appear in ./output.

# 6. Open the dashboard: http://localhost:8080
```

## Running the published image

Each release tag publishes a private image to Docker Hub
(`davexre/handbrake-batch:<tag>` and `:latest` — ADR 0007), so a
deployment can pull instead of building:

```bash
# 1. Authenticate once — the repository is private, so anonymous
#    pulls fail until logged in.
docker login

# 2. In your compose file, replace the build: block with the image:
#      image: davexre/handbrake-batch:v1.0.0
#    (the published image is the CPU build — GPU/VAAPI deployments
#    build locally, see GPU support)

# 3. Pull and run.
docker compose pull && docker compose up -d
```

Building from source remains the documented path for custom builds
and the GPU variant; the published image is simply the release build,
built and pushed by the same gate that cut the tag (ADR 0005).

## Directory layout

```
handbrake-batch/
├── Dockerfile                   # Multi-stage image (Go builder + Debian slim)
├── docker-compose.yml           # Single service, three volume mounts
├── .env.example                 # Orchestrator environment keys (ADR 0013)
├── config.example.json          # Copy-safe config.json starting point (ADR 0013)
├── README.md                    # This file
├── GLOSSARY.md                  # Domain terms
├── default-preset.json           # The watcher's default HandBrake preset
├── watcher/                     # Go watcher daemon
│   ├── go.mod
│   ├── cmd/watcher/main.go      # Entrypoint, signal handling, heartbeat
│   └── internal/
│       ├── config/              # Env + /config/config.json loading
│       ├── poller/              # fsnotify + polling, stability gate
│       ├── discovery/           # durable-state decision tree (skip / restore / re-arm)
│       ├── queue/               # Job queue, dedupe, park/re-arm, pause
│       ├── selection/           # ffprobe probe + audio/subtitle Selection policy
│       ├── encode/              # HandBrakeCLI exec, streaming, exit codes
│       ├── journal/             # append-only JSONL completion journal (skip oracle)
│       ├── inflight/            # running encodes: live progress + cancel hooks
│       ├── api/                 # HTTP API, SSE progress, embedded dashboard page
│       └── state/               # .failed sidecar read/write
├── input/                       # (you create) watched media folder
├── output/                      # (created) processed .m4v files
└── config/                      # (you create) preset.json + config.json
```

## Configuration

Since v1.3.0 (ADR 0013), refined by v1.4.0 (ADR 0014), the surfaces split by
**who needs to know**:

- **Environment variables** are exactly what compose itself interpolates —
  nothing else. `WORK_DIR` (the healthcheck reads it), `API_PORT` (the ports
  mapping), and identity (`PUID`/`PGID`, applied by compose's `user:` line
  before the watcher exists). The **config directory is not a knob**: it is
  hardcoded to `/config` as the image's mount contract, with a
  `-config-dir` flag as the escape for non-docker runs.
- **`/config/config.json`** owns everything else, including the watched
  paths: `INPUT_DIR` and `OUTPUT_DIR` are config.json keys now (ADR 0014) —
  their defaults match the standard mount targets, so a standard deployment
  sets nothing. The repo ships **`config.example.json`** as a copy-safe
  starting point — every value is the baked-in default, so an unedited copy
  changes nothing until you edit it (`cp config.example.json
  /path/to/config/config.json`). Env forms of config.json's keys **still
  work in v1.4.0** but log a deprecation warning at startup naming the key's
  config.json home; **v2.0 removes them**, logging any still-set value as
  ignored (ADR 0012's rule: a missed migration is visible, never silent).
  Durations are strings (`"5s"`, `"300"`); numbers may be bare or quoted.
  And a deployment pointing at a populated tree it does not want processed
  should arm the census: `"SKIP_EXISTING_ON_START": 1` — the watcher never
  guesses; without the option, every discovered file is work (the v1.3.0
  soak's other lesson).
- **The watcher refuses to start on a phantom `INPUT_DIR`** (ADR 0014): a
  mount that doesn't exist is a broken deployment, named in `docker logs`,
  not an invisible zombie.

### Orchestrator environment (compose)

| Variable | Default | Meaning |
|---|---|---|
| `WORK_DIR` | *(unset: `OUTPUT_DIR`)* | Work root for everything that is not an output — `.processing` staging, `.failed` sidecars, journal, heartbeat, census marker (ADR 0011). The healthcheck reads it from the container's runtime env (`CMD-SHELL` + `$$`), so it stays env. Unset means the pre-option layout, sidecars next to outputs; the first startup under a different root migrates the legacy state files, logging what moved |
| `API_PORT` | `8080` | Dashboard + HTTP API listen port (no auth; LAN-only) |
| `PUID` / `PGID` | — | Process identity, applied by compose's `user:` line **before the watcher exists**; the watcher itself never reads these |

### Watcher configuration (`/config/config.json`)

| Key | Default | Meaning |
|---|---|---|
| `INPUT_DIR` | `/input` | Watched source folder — the standard mount target; override only for nonstandard mounts, and with the **container** path (ADR 0014). A nonexistent input refuses startup |
| `OUTPUT_DIR` | `/output` | Published `.m4v` destination folder — same story as `INPUT_DIR` |
| `PRESET_FILE` | `/config/preset.json` | HandBrake preset JSON path |
| `PRESET_NAME` | `handbrake-batch default` | HandBrake preset name (from JSON) |
| `HAND_BRAKE` | `/usr/local/bin/HandBrakeCLI` | HandBrakeCLI executable |
| `FFPROBE` | `/usr/bin/ffprobe` | ffprobe executable |
| `DRY_RUN` | `0` | `1` = show commands, don't encode |
| `MAX_JOBS` | `1` | Concurrent encodes (goroutines) |
| `STABILITY_SECONDS` | `60` | Size+mtime stability window before enqueue |
| `MAX_ATTEMPTS` | `5` | Retries before a job is parked |
| `SHUTDOWN_GRACE` | `300` | Seconds to let in-flight encode finish on SIGTERM |
| `POLL_INTERVAL` | `5s` | Fallback poll interval (fsnotify primary) |
| `HISTORY_MAX_ENTRIES` | `10000` | Completion journal cap; oldest pruned first |
| `SKIP_EXISTING_ON_START` | `0` | `1` = at this startup (if the census hasn't run yet), files already in the input tree are durably recorded as skipped instead of processed; only files that arrive or change afterwards are handled (ADR 0009) |
| `DEBUG_LOGGING` | `0` | `1` = the poller's verbose logging — a documented key at last (ADR 0013): until now the env var was read by the poller directly, outside every documented surface |
| `JOURNAL_VOUCH` | `1` | ADR 0016: a journal entry matching the source's fingerprint vouches completion **even when the encoded file has moved on** from its published path — the default, for deployments whose tooling relocates finished encodes. `0` restores the output-must-exist rule (deleting an output then forces a re-encode). config.json-only, no env form |
| `OUTPUT_MAPPINGS` | *(unset)* | The ordered rule list rewriting input-relative paths into the output tree (ADR 0010) — a list, so **config.json-only**, no env form. A rule's replace may carry `{{alpha}}` (issue #70, ADR 0019): it expands per file to the bucket its title sorts under — `A`…`Z`, or `0-9` for digits — e.g. `{"match": "^movies/", "replace": "Movies/{{alpha}}/"}` puts *The Blues Brothers* under `Movies/B/` |
| `ALPHA_IGNORE_PREFIXES` | `["the"]` | The leading title words ignored when `{{alpha}}` buckets (issue #70): *The Big Run* sorts under `B`, not `T`. config.json-only, no env form |

## Sonarr quality upgrades

Sonarr may "upgrade" a file's quality by replacing it with a higher-quality
encode while handbrake-batch is still transcoding it — potentially after the
stability window has passed. If the source file changes size or mtime while a
job is in-flight, the watcher detects the change (fsnotify, with a polling
fallback), signals the in-flight HandBrakeCLI encode to stop,
removes any partial output, and lets the poller re-enqueue the file once it
re-stabilizes. The restarted job is a fresh encode (attempts reset) against
the newer file.

This means an in-flight encode is never silently left running against a
stale file, and a `.failed` sidecar is not written for a cancellation —
the file is simply re-processed once stable. Until it re-stabilizes, the
dashboard lists it under **Awaiting stability** (not queued — the
stability window exists precisely because the file is not ready); the
same section lists newly arrived files while they are still copying in.

An upgrade that lands while the watcher is *stopped* is caught on the next
startup scan: the journal's recorded fingerprint no longer matches the new
source, so the file is re-encoded with a fresh attempt budget (and any
failure record from the old source is cleared). The same fingerprint check
also re-arms a parked job whose source file changed. A **held** job is the
exception on both counts (ADR 0004): neither a change report nor a
fingerprint mismatch releases a hold — the operator said "do not encode
this until I say," and only the Re-arm command runs it.

## GPU support

GPU is optional but first-class. Build with `GPU=1` to install VAAPI drivers
and build HandBrake with `--enable-vaapi`, then map `/dev/dri` into the
container:

```bash
# Build with VAAPI drivers (Intel/AMD /dev/dri).
docker build --build-arg GPU=1 -t handbrake-batch:gpu .

# Run with /dev/dri passthrough.
docker run --device /dev/dri:/dev/dri ...
```

With `docker compose`, uncomment the `devices:` block in `docker-compose.yml`.
If `/dev/dri` is not present at runtime, the container falls back to CPU-only
encoding automatically — the preset's `VideoEncoder` (x264 by default) controls
the actual codec.

## Full docker compose example

This example shows every option in use: custom input/output/config folders,
all watcher environment overrides, a pinned HandBrake ref, GPU (VAAPI) device
passthrough, and the read-only input mount. Save it as `docker-compose.yml`
and adjust the host paths to your media library.

```yaml
services:
  handbrake-batch:
    build:
      context: .
      args:
        # Set "1" to install VAAPI drivers and build HandBrake with --enable-vaapi.
        # Leave "0" (or omit) for CPU-only encoding.
        GPU: "1"
        # Pin a specific HandBrake ref (tag/branch/commit). Defaults to master.
        HANDBRAKE_REF: "1.9.0"
    image: handbrake-batch:latest
    container_name: handbrake-batch
    restart: unless-stopped
    # Identity: applied here, before the watcher exists — the orchestrator's
    # job (ADR 0013); the watcher itself never reads PUID/PGID.
    user: "${PUID}:${PGID}"
    environment:
      # ADR 0014: the mounts are the contract. The watcher's defaults
      # (INPUT_DIR=/input, OUTPUT_DIR=/output, the config dir hardcoded
      # to /config) match the volume targets below — declare nothing
      # unless your mounts are nonstandard, and then do it in
      # /config/config.json, not here. WORK_DIR is the one path that
      # stays env — the healthcheck reads it from the container's
      # runtime environment.
      - WORK_DIR=${WORK_DIR:-/output}
      # Identity: applied by the user: line below; the watcher never
      # reads these.
      - PUID=13013
      - PGID=13000
    volumes:
      # Watched source folder — mounted read-only so the container cannot modify it.
      - /mnt/media/input:/input:ro
      # Processed .m4v files land here, mirrored from input's folder structure.
      - /mnt/media/output:/output
      # HandBrake preset JSON and config.json (the watcher's behavioral
      # configuration, ADR 0013).
      - /mnt/media/config:/config:ro
      # The work root, when WORK_DIR is set (ADR 0011).
      - /mnt/media/work:/work
    # Dashboard + HTTP API. The host port is env-tunable; the container
    # always listens on 8080. No auth by design — LAN-only trust model
    # (docs/adr/0003).
    ports:
      - "${API_PORT:-8080}:8080"
    # GPU (VAAPI) passthrough for Intel/AMD /dev/dri. Requires GPU: "1" build arg.
    devices:
      - /dev/dri:/dev/dri
    healthcheck:
      # The poller's loop refreshes the heartbeat every POLL_INTERVAL
      # (5s by default); find exits non-zero once it is older than 2 minutes,
      # so a stalled watcher goes unhealthy even though the file still exists.
      # The heartbeat lives under the work root (ADR 0011) — /output unless
      # WORK_DIR says otherwise. CMD-SHELL + $$ (compose's literal-dollar
      # escape) makes the shell INSIDE the container expand $WORK_DIR at
      # check time, reading the runtime environment — the same source the
      # watcher reads. Do NOT write the interpolation form
      # "${WORK_DIR:-/output}" here: compose resolves that from the
      # project-level (.env/shell) variables at parse time, and a WORK_DIR
      # set only in environment: silently falls back to /output — the
      # v1.3.0 soak caught exactly that drift. Keep the -mmin window
      # comfortably above POLL_INTERVAL.
      test: ["CMD-SHELL", "find \"$${WORK_DIR:-/output}/.heartbeat\" -mmin -2"]
      interval: 30s
      timeout: 10s
      retries: 3
      start_period: 60s
```

```bash
# Build with GPU support and run.
docker compose up --build

# CPU-only (omit GPU build arg and the devices: block above).
docker compose up --build

# View logs until the heartbeat appears and the healthcheck goes healthy.
docker compose logs -f

# Confirm the container is healthy.
docker compose ps

# Drop media files into the host input folder; processed .m4v files appear
# in the host output folder.
```

## Building HandBrake from source

There is no official Linux CLI release tarball for HandBrake (only a Flatpak,
which we do not use), so the Dockerfile builds HandBrake from source using the
official build process
(https://handbrake.fr/docs/en/latest/developer/build-linux.html).

By default it tracks `master`. Pin a specific ref with:

```bash
docker build --build-arg HANDBRAKE_REF=1.9.0 -t handbrake-batch:cpu .
```

The build installs the full Debian dependency set from the official HandBrake
docs, configures with `--disable-gtk` (CLI only), and adds `--enable-vaapi`
when `GPU=1`. The resulting `HandBrakeCLI` binary is copied into the final
runtime image.

## Preset notes

The shipped default (`default-preset.json`, preset name "handbrake-batch
default") has two audio output slots and Foreign Audio Search enabled.
Slot 1 is **Auto Passthru** — the selected source track passes through
unchanged when its codec is `aac`, `ac3`, or `eac3` (the
`AudioCopyMask`), stereo included; any other codec (DTS, FLAC, Opus, …)
encodes to AC3 instead (the preset's `AudioEncoderFallback`). Slot 2 is
an AAC 192 transcode with a Dolby Pro Logic II mixdown (plain stereo
when the source is stereo). The Selection policy chooses one English
audio input and duplicates it into both output slots; subtitles use
Foreign Audio Scan burned into the output. **The two-slot audio layout
is a code contract** — `buildArgs` passes `--audio N,N` — so a custom
preset must also have exactly two audio slots or the duplication lands
wrong.

The slot settings reach HandBrake via the command line, not the preset
file alone: HandBrakeCLI ignores a preset's `AudioList` for tracks
selected with `--audio`, so the watcher translates the preset's two
slots into per-track flags (`--aencoder`, `--mixdown`, `--ab`,
`--arate`) at startup. The failure policy is split by what HandBrakeCLI
can still do: a preset that **loads but doesn't translate** (wrong slot
count, quality-mode audio) logs a loud warning and encodes with
HandBrakeCLI's default audio rather than guessing; a preset HandBrakeCLI
**cannot load at all** (unparseable JSON, or no preset named `PRESET_NAME`
in it) makes the watcher refuse to start — every encode would exit
before starting, so churning the queue against it is worse than
useless. One exception: a deployment that mounts **no preset file**
uses the default preset baked into the image, with a startup log line
naming both paths — a mounted file is always authoritative, only
absence falls back. Because the translation reads the same file
HandBrakeCLI does, **the code and a custom preset ship together**:
after changing either, re-copy your preset to the config mount so its
slots match what the translation expects.

What the default actually encodes (deliberately unchanged from the
long-shipped ReBurn reference it replaces, so existing libraries stay
consistent — ADR 0006): x264 constant quality RF 18, a 720×480
maximum-size ceiling, forced 29.97 CFR framerate, auto-crop, MP4 with
chapters and metadata passthrough. Re-authoring the targets (a 1080p
ceiling, same-as-source framerate, or HEVC) is a one-file preset change
plus a soak when you want it.

`PRESET_NAME` is a static default (not derived from the JSON) so that preset
files containing multiple presets don't cause ambiguity. Override with the
`PRESET_NAME` env var if your preset differs.

## Development

Run the watcher locally (requires Go 1.20+ and HandBrakeCLI + ffprobe on PATH):

```bash
cd watcher
go mod tidy
go run ./cmd/watcher \
  -input-dir /tmp/input \
  -output-dir /tmp/output
```

Process-level smoke test for the durable-state behavior (fake binaries,
fresh processes, restart/upgrade cycles):

```bash
scripts/smoke-durable-state.sh
```

Process-level smoke test for the dashboard and HTTP API (fake binaries,
one running watcher, curl-driven commands — pause, cancel, re-arm,
re-encode):

```bash
scripts/smoke-web-ui.sh
```

Process-level smoke test for the startup-skip census (fake binaries,
fresh phases: census, restart, a new arrival, Re-arm, a source
change):

```bash
scripts/smoke-startup-skip.sh
```

Process-level smoke test for the output mapping (fake binaries, fresh
phases: mapped encodes, a mirrored unmatched path, the skip oracle across
a restart, a broken rule refusing startup):

```bash
scripts/smoke-output-mapping.sh
```

Process-level smoke test for the work root (fake binaries, fresh
phases: a legacy deployment accruing state next to outputs, the
one-time adoption when `WORK_DIR` activates, fresh failures landing
at the work location, a restart holding everything):

```bash
scripts/smoke-work-root.sh
```

No `Makefile` in v1 — `docker compose` is the primary interface.

## Releasing

A release is a **gated, annotated semver tag** on `main`, plus a
generated changelog section — the process an operator runs, not CI
(Docker Hub publishing is tracked separately and consumes the tag):

```bash
scripts/release.sh v1.0.0        # gate, changelog, tag; prints push reminder
scripts/release.sh v1.0.0 --push # same, then pushes main and the tag
```

With `--push`, the script verifies the Docker Hub secrets are
provisioned before pushing the tag (or asks you to confirm, when the
token in use cannot check) — the tag push is the publish workflow's
trigger, and it refuses to fire a pipeline that cannot run.

The gate: a clean tree on `main`, `go vet` + `go test -race`, and every
process-level smoke (`scripts/smoke-*.sh` — the list is the glob, so a new
smoke joins the gate the moment it lands) — your soak is the workstream gate; the suite is
the release gate. The changelog section is generated from the commit
subjects and bodies since the previous tag (`CHANGELOG.md`, committed
riding the tag): the repo writes commit bodies as rationale, so the
changelog maintains itself. Sections are generated — never hand-edited.

**Publishing is automated from the tag** (ADR 0007): pushing a release
tag triggers the publish workflow, which builds the image and pushes
`davexre/handbrake-batch:<tag>` and `:latest` — see *Running the
published image*. First-time setup (Docker Hub token, repo secrets,
server login) is walked through by
`scripts/provision-publish-credentials.sh`.

**Versioning policy** (ADR 0012): fixes → patch, features → minor,
breaking → major; you pick the number each release, and the changelog
names the call and why. **Breaking** means anything that can change a
running deployment's behavior without the operator acting: a config knob
that stops being read, a changed default, moved state, a changed file
format, or a new startup refusal. **Removed surfaces owe a warning
release:** a knob slated for removal keeps working for one release
while logging a loud deprecation that names its replacement; the next
release removes it, and any still-set value logs at startup as ignored
— a missed migration is visible, never silent. **Two identities, tied
per release:** the tag is what users report; the `buildVersion`
date-string in the startup log is what a soak pinpoints (`build=…`), and
each changelog section records the build string it shipped.

## Roadmap

Future work is parked in GitHub Issues, labeled
[`parking-lot`](https://github.com/davexre/handbrake-batch/issues?q=is%3Aissue+is%3Aopen+label%3Aparking-lot) —
unsequenced ideas with their motivation and open questions; nothing
there is committed. A workstream starts when the operator sequences an
item out of the parking lot (new `docs/workstreams.md` row + ADR);
workstream sequencing and status live in `docs/workstreams.md`.
