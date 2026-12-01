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
3. **Skip check** — A discovered file whose final output exists *and* whose
   source size+mtime match its entry in the completion journal
   (`/output/.history.jsonl`) is counted as processed and skipped — including
   across restarts. A source that no longer matches its journal entry (e.g. a
   Sonarr quality upgrade, even one that landed while the watcher was down) is
   re-encoded with a fresh attempt budget. Outputs that predate the journal
   get an *inferred completion* entry: skipped once, upgraded to a *witnessed
   completion* on their next encode.
4. **Transcode** — Each file is probed with ffprobe and a Selection policy
   picks its audio and subtitle tracks (English audio preferred, forced
   subtitles burned, Foreign Audio Scan fallback); HandBrakeCLI then encodes
   it with the configured preset.
5. **Publish** — Encodes land in `<output>/.processing/…` and are atomically
   `mv`ed into their final mirrored path, so consumers never see a partial file.
6. **Failure handling** — Failed encodes get a `.failed` sidecar next to the
   *final* output path with attempt count and last error, exponential backoff
   (`2^attempt` minutes), and are parked after `MAX_ATTEMPTS` (default 5). A
   source file change re-arms a parked or failed job: fresh encode, fresh
   attempt budget, sidecar cleared.

## Durable state and restarts

Queue state survives container restarts (see `docs/adr/0002`):

- **Completions** live in the append-only JSONL journal at
  `<output>/.history.jsonl`, capped at `HISTORY_MAX_ENTRIES` (default 10,000;
  oldest entries pruned first). Each entry records the source's size+mtime at
  encode time — the fingerprint the skip check compares against.
- **Failures** live in per-output `.failed` sidecars. On startup, every
  discovered file with a sidecar re-enters the queue with its attempt budget
  intact, or stays parked if the budget is spent. Backoff timers start fresh —
  a restart never leaves a job waiting out a backoff it already partially
  served, but it never wipes the budget either.
- **Skipped is not re-encoded**: after a restart, completed files are skipped
  by the journal check rather than re-encoded. Deleting the journal
  re-encodes everything (outputs are re-verified and re-journaled as
  witnessed completions).

## Quick start

```bash
# 1. Clone and enter the directory.
cd handbrake-batch

# 2. Copy the env example and adjust paths if needed.
cp .env.example .env

# 3. Place your HandBrake preset JSON at ./config/preset.json.
#    (The repo ships "ReBurn for HB (linux) 1.x v1.0.json" as a reference.)

# 4. Build and run.
docker compose up --build

# 5. Drop media files into ./input. Processed .m4v files appear in ./output.
```

## Directory layout

```
handbrake-batch/
├── Dockerfile                   # Multi-stage image (Go builder + Debian slim)
├── docker-compose.yml           # Single service, three volume mounts
├── .env.example                 # Environment variable defaults
├── README.md                    # This file
├── GLOSSARY.md                  # Domain terms
├── ReBurn for HB (linux) 1.x v1.0.json   # Reference HandBrake preset
├── watcher/                     # Go watcher daemon
│   ├── go.mod
│   ├── cmd/watcher/main.go      # Entrypoint, signal handling, heartbeat
│   └── internal/
│       ├── config/              # Env + /config/config.json loading
│       ├── poller/              # fsnotify + polling, stability gate
│       ├── discovery/           # durable-state decision tree (skip / restore / re-arm)
│       ├── queue/               # Job queue, dedupe, park/re-arm
│       ├── selection/           # ffprobe probe + audio/subtitle Selection policy
│       ├── encode/              # HandBrakeCLI exec, streaming, exit codes
│       ├── journal/             # append-only JSONL completion journal (skip oracle)
│       └── state/               # .failed sidecar read/write
├── input/                       # (you create) watched media folder
├── output/                      # (created) processed .m4v files
└── config/                      # (you create) preset.json + config.json
```

## Configuration

All settings are environment variables (`.env.example` documents them). The
watcher also reads an optional flat JSON file at `/config/config.json` whose
keys mirror the env var names; env vars take precedence.

| Variable | Default | Meaning |
|---|---|---|
| `INPUT_DIR` | `/input` | Watched source folder (read-only mount) |
| `OUTPUT_DIR` | `/output` | Published `.m4v` destination folder |
| `CONFIG_DIR` | `/config` | Preset + config mount |
| `PRESET_FILE` | `/config/preset.json` | HandBrake preset JSON path |
| `PRESET_NAME` | `ReBurn for HB (linux) 1.x v1.0` | HandBrake preset name (from JSON) |
| `HAND_BRAKE` | `/usr/local/bin/HandBrakeCLI` | HandBrakeCLI executable |
| `FFPROBE` | `/usr/bin/ffprobe` | ffprobe executable |
| `DRY_RUN` | `0` | `1` = show commands, don't encode |
| `MAX_JOBS` | `1` | Concurrent encodes (goroutines) |
| `STABILITY_SECONDS` | `60` | Size+mtime stability window before enqueue |
| `MAX_ATTEMPTS` | `5` | Retries before a job is parked |
| `SHUTDOWN_GRACE` | `300` | Seconds to let in-flight encode finish on SIGTERM |
| `POLL_INTERVAL` | `5s` | Fallback poll interval (fsnotify primary) |
| `HISTORY_MAX_ENTRIES` | `10000` | Completion journal cap (`<output>/.history.jsonl`); oldest pruned first |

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
stale file, and a `.failed` sidecar is not written for a cancellation — the
file is simply re-processed once stable.

An upgrade that lands while the watcher is *stopped* is caught on the next
startup scan: the journal's recorded fingerprint no longer matches the new
source, so the file is re-encoded with a fresh attempt budget (and any
failure record from the old source is cleared). The same fingerprint check
also re-arms a parked job whose source file changed.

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
    environment:
      - INPUT_DIR=/input
      - OUTPUT_DIR=/output
      - CONFIG_DIR=/config
      - PRESET_FILE=/config/preset.json
      - PRESET_NAME=ReBurn for HB (linux) 1.x v1.0
      - HAND_BRAKE=/usr/local/bin/HandBrakeCLI
      - FFPROBE=/usr/bin/ffprobe
      - DRY_RUN=0
      - MAX_JOBS=2
      - STABILITY_SECONDS=60
      - MAX_ATTEMPTS=5
      - SHUTDOWN_GRACE=300
      - POLL_INTERVAL=5s
    volumes:
      # Watched source folder — mounted read-only so the container cannot modify it.
      - /mnt/media/input:/input:ro
      # Processed .m4v files land here, mirrored from input's folder structure.
      - /mnt/media/output:/output
      # HandBrake preset JSON and optional config.json.
      - /mnt/media/config:/config:ro
    # GPU (VAAPI) passthrough for Intel/AMD /dev/dri. Requires GPU: "1" build arg.
    devices:
      - /dev/dri:/dev/dri
    healthcheck:
      # The poller's loop refreshes /output/.heartbeat every POLL_INTERVAL
      # (5s by default); find exits non-zero once it is older than 2 minutes,
      # so a stalled watcher goes unhealthy even though the file still exists.
      # Keep the -mmin window comfortably above POLL_INTERVAL.
      test: ["CMD", "find", "/output/.heartbeat", "-mmin", "-2"]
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

The reference preset (`ReBurn for HB (linux) 1.x v1.0.json`) has two audio
output slots (AC3 passthrough + AAC transcode) and Foreign Audio Search enabled.
The Selection policy chooses one English audio input and duplicates it into
both output slots; subtitles use Foreign Audio Scan burned into the output.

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

No `Makefile` in v1 — `docker compose` is the primary interface.

## Roadmap (out of v1)

- Web UI / HTTP API (incl. queue dashboard and basic metrics)
- Plex / Jellyfin library rescan notifications
- Metadata lookup or automatic file renaming
- Per-content-type preset routing

Workstream sequencing and status live in `docs/workstreams.md`.
