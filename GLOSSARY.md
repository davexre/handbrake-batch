# handbrake-batch

Single context: batch media transcoding with HandBrakeCLI, watched by a Go daemon on a Linux media server.

## Language

**Selection**:
The chosen input audio/subtitle track and burn-in mode for one file.
_Avoid_: track pick, stream choice

**Forced subtitle**:
A subtitle track marked `disposition.forced == 1` or whose title contains "Forced", intended to display only foreign-language segments.
_Avoid_: forced sub, burn-in (burn-in is the action, not the track)

**Foreign Audio Scan**:
HandBrake's automatic subtitle scan that burns forced subtitles for detected foreign-audio segments.
_Avoid_: FAS, scan

**Skip**:
A file whose output already exists; counted as processed but not re-encoded.
_Avoid_: completed, done (those imply success, not just existence)

**Sidecar**:
A `.failed` text file next to an output path, recording failure attempts and the last error.
_Avoid_: error log, ledger

**Stability window**:
The period a file's size and mtime must be unchanged before it is enqueued.
_Avoid_: settle time, ready check

**Atomic publish**:
Encode to `<output>/.inprogress/…` then `mv` into the final path so consumers never see a partial file.
_Avoid_: temp rename, publish

**Input / Output**:
The watched source folder and the published destination folder; output mirrors input's relative directory structure.
_Avoid_: in, out, source, dest (ambiguous with single files)

**Job**:
A single input file tracked through the watcher's queue, from discovery to encode to publish or park.
_Avoid_: task, item, unit

**Worker**:
A goroutine that runs `hbbatch` for one job at a time; `MAX_JOBS` bounds the concurrency.
_Avoid_: process, handler

**Parked**:
A job that has exceeded `MAX_ATTEMPTS` and will no longer be retried until re-armed.
_Avoid_: dead, failed forever

**Re-arm**:
Re-enqueue a parked or failed job when its source file's size or mtime changes.
_Avoid_: reset, retry

**Heartbeat**:
A file touched each watcher loop iteration; its mtime drives the container healthcheck.
_Avoid_: health ping, keepalive

**Preset**:
The HandBrakeCLI preset JSON file, mounted at `/config`, which controls all encoding parameters.
_Avoid_: profile, template
