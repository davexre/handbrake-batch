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
A discovered file whose source size+mtime match its witnessed journal entry — counted as processed and not re-encoded, whether or not the encoded file still sits at its published path (ADR 0016; `JOURNAL_VOUCH: 0` restores the output-must-exist rule).
_Avoid_: completed, done (those imply success, not just existence)

**Sidecar**:
A `.failed` text file beside an output path — or under the work root, mirroring the output tree's structure, when one is configured — recording failure attempts and the last error — or one of its other statuses: a held flag (ADR 0004) or the startup-skip mark (ADR 0009).
_Avoid_: error log, ledger

**Startup skip**:
A file present in the input tree at the census that runs when `SKIP_EXISTING_ON_START` first activates, durably recorded in its sidecar and restored as skipped at every startup; encoded normally once its source changes, or released deliberately by Re-arm.
_Avoid_: initial skip, pre-existing skip, ignored file

**Stability window**:
The period a file's size and mtime must be unchanged before it is enqueued.
_Avoid_: settle time, ready check

**Atomic publish**:
Encode to `<output>/.processing/…` then `mv` into the final path so consumers never see a partial file.
_Avoid_: temp rename, publish

**Input / Output**:
The watched source folder and the published destination folder; output mirrors input's relative directory structure unless an output mapping rule rewrites it.
_Avoid_: in, out, source, dest (ambiguous with single files)

**Output mapping**:
The ordered regex rules in config.json's `OUTPUT_MAPPINGS` list (ADR 0010) that rewrite an input-relative path to its output-relative path — first match wins, a path no rule matches mirrors, the `.m4v` extension swap always applies last.
_Avoid_: path aliasing, routing, rewrite table

**Work root**:
The directory where the watcher keeps everything that is not an output — the `.processing` staging tree, sidecars, the Journal, the heartbeat, and the startup-skip marker (ADR 0011) — mirroring the output tree's structure. Defaults to the output root; `WORK_DIR` relocates it, and the first startup under a new root migrates the legacy state once.
_Avoid_: work dir (that is the env var's name; the concept is a root), scratch space, state dir

**Job**:
A single input file tracked through the watcher's queue, from discovery to encode to publish or park.
_Avoid_: task, item, unit

**Worker**:
A goroutine that encodes one job at a time; `MAX_JOBS` bounds the concurrency.
_Avoid_: process, handler

**Parked**:
A job that has exceeded `MAX_ATTEMPTS` and will no longer be retried until re-armed.
_Avoid_: dead, failed forever

**Backoff**:
The wait before a failed job retries: `2^attempt` minutes, capped at 24h. After a restart it starts fresh, while attempts and Parked status persist (ADR 0002).
_Avoid_: cooldown, delay

**Re-arm**:
Re-enqueue a parked or failed job when its source file's size or mtime changes.
_Avoid_: reset, retry

**Awaiting stability**:
A discovered source inside its stability window — newly arrived and still copying, or changed since it was last seen — that will enter the queue and encode once it stops changing.
_Avoid_: pending, waiting, incoming, re-arming (a first-time copy has never been armed)

**Heartbeat**:
A file touched each watcher loop iteration; its mtime drives the container healthcheck.
_Avoid_: health ping, keepalive

**Pause**:
A queue command: workers finish in-flight encodes, then start nothing new until resumed. Not remembered across restarts.
_Avoid_: halt, suspend, stop

**Cancel (operator)**:
Stopping an in-flight encode by command from the API or UI; the job becomes Parked with attempts preserved, re-armable by UI action or source change.
_Avoid_: abort, kill

**Hold**:
An operator command that parks a queued job without spending an attempt — "do not encode this until I say." It outlasts restarts and blocks re-arm: a source change never releases it, only an explicit Re-arm does.
_Avoid_: de-queue, skip, cancel (Cancel stops an in-flight encode and re-arms on its own)

**Forget**:
An operator command that removes a queued or parked job whose output already exists: the pending cycle is dropped, the sidecar cleared, and the existing output journaled as the completion for the source's current state — it will not encode again until the source changes.
_Avoid_: delete (nothing is removed from disk), skip (Skip is the oracle's own decision)

**Source-change cancel**:
The automatic stopping of an in-flight encode when its source file changes (e.g. a Sonarr quality upgrade); the file is re-encoded once it re-stabilizes, with attempts reset.
_Avoid_: upgrade cancel, interrupt

**Journal**:
The persisted record of completed jobs; the basis for re-encoding a previously completed file and for skipping unchanged sources whose output exists.
_Avoid_: history, log

**Witnessed completion**:
A journal entry written after this watcher completed the encode itself.
_Avoid_: confirmed, done

**Moved completion**:
A journal-vouched completion whose encoded file has left its published path — moved away by the operator's tooling (ADR 0016). Treated as complete: never re-encoded on discovery, still listed in Recent completions; the deliberate re-do paths are the Re-encode command or a source change.
_Avoid_: deleted output (nothing was deleted), orphan, lost file

**Inferred completion**:
A journal entry written because the output exists but this watcher never encoded it; becomes a witnessed completion on its next encode.
_Avoid_: assumed, guessed, seems-encoded

**Fingerprint**:
The source's size and mtime recorded at encode time; the journal compares a discovered file's current stat against it to decide Skip versus re-encode.
_Avoid_: hash, checksum (nothing is content-derived)

**Re-encode**:
Re-enqueue a previously completed job by operator command, producing a fresh encode that replaces the existing output; requires the source file to still exist.
_Avoid_: re-run, redo, retry (retry is for failed jobs)

**Preset**:
The HandBrakeCLI preset JSON file, mounted at `/config`, which controls all encoding parameters.
_Avoid_: profile, template
