# Changelog

Generated at each release by scripts/release.sh (ADR 0005): each
section is produced from the commit subjects and bodies since the
previous tag. Sections are generated — never hand-edited; if a
section is wrong, the fix belongs in the generator or the commits,
not in this file.

## v1.0.0 — 2026-12-03

Build: `2026-12-03-default-preset`

### Added

- **feat: tag-triggered Docker Hub publish pipeline (#19, #30-#32)**
  The entire CI surface of ADR 0007: .github/workflows/publish.yml — one job, no matrix, plain docker build/push steps (stdlib-first CI, no third-party actions) — triggered by v* tag pushes, the release gate's output per ADR 0005, so it publishes rather than re-gates. CPU build, amd64, davexre/handbrake-batch private, vX.Y.Z plus latest. It deliberately fails until the credentials exist: its first real fire is v1.0.0 and that should not happen unprovisioned. The adoption docs (README's Running-the-published-image section, private-pull note, GPU-stays-local-build) land with the workflow because a documented pull that cannot work is worse than none. The credentials themselves are operator-manual (issue #31): scripts/provision-publish-credentials.sh walks the three human-only steps — Hub token (verified live against the Hub API before anything is saved; deliberately never written to any local file, its persistence homes are the GitHub secret and the server's docker login), the two repo secrets the workflow reads, and the media server's authenticated pull login — committed per the repo's scripts-as-process-home culture so a cold start re-runs it instead of re-asking an AI. No watcher code touched, so no buildVersion bump; unit suite re-verified for branch hygiene.

- **feat: default-preset.json — ReBurn's parameters under our own name (#21)**
  ReBurn leaves the repo; the shipped default is default-preset.json, preset name 'handbrake-batch default', parameters byte-identical to ReBurn except the one name line — verified by diffing the parsed JSONs before the old file was deleted (a text-level substitution, so formatting is untouched too; the diff is literally 101c101). The operator's three calls (ADR 0006): keep the 480p/RF18/29.97 parameters for library consistency, keep the two-slot AC3+AAC audio layout (the Selection duplication contract, zero code change), and the stable name with no target baked in. Every reference now points at the new name (config default, Dockerfile, compose, .env.example, encode tests) and the README's preset notes now state what the default actually encodes — targets the ReBurn era never documented — plus the two-slot contract for custom presets. A new contract test pins the seam from the code side: the shipped file parses, carries exactly the two audio slots buildArgs duplicates into, keeps Foreign Audio Search on for the Selection scan mode, x264 RF18 as documented, and its name equals the config default — preset and code cannot silently drift apart. buildVersion bumps to 2026-12-03-default-preset; 93 tests with -race, both smokes green.

- **feat: the release gate, tag, and generated changelog (ADR 0005)**
  The necessary code the issue asked for, in two scripts with one seam: scripts/release.sh owns the process (refuse non-main or dirty trees, reject malformed or existing versions, run the full gate — vet + test -race + both smokes — generate the changelog section, commit it, cut the annotated tag recording the shipped buildVersion; --push opt-in, publishing deliberately left to issue #19), and scripts/changelog-section.sh is the pure generator so it is inspectable and testable on its own: commits since the previous tag, grouped by conventional-commit prefix (workstream features under Added, fixes under Fixed), bodies included because the repo writes them as rationale — the changelog maintains itself and reads like the ledger. CHANGELOG.md lands as the script-owned stub; the README gains the Releasing section with the version policy (fixes patch, features minor, contract changes major) and the two-identities note. Bash 3.2 throughout, per the smoke lesson. Verification without cutting a real release: gate refusals exercised live (this branch correctly refuses), the generator run against the full 70-commit history (four ordered sections, bodies indented, no leaked separators — after fixing git's %x-hex-only format escapes, BWK awk's lack of octal string escapes, git's per-record trailing newline, and an apostrophe inside the awk program that terminated its shell quoting), and the splice simulated against a hypothetical prior release. First real exercise is v1.0.0 after queue-control merges.

- **feat: Forget — drop a queued or parked cycle, output stands (#28)**
  The operator's scenario: re-encode a video, hold it, and it can never be removed — Parked offered only Re-arm, which encodes the thing they decided not to encode. The scope they chose ("previously encoded") is the design gift: for a job whose output exists, there is a clean end-state — the existing output STANDS as the completion for the source's current state — which makes removal durable. POST /api/forget drops the pending or parked cycle (running refuses; Cancel's territory), clears the sidecar so a held job cannot resurrect as parked after a restart, and journals the current source fingerprint when the journal does not already vouch it, so the skip oracle keeps the job gone across restarts and rescans until the source changes again. An already-vouched source gets no new entry — re-appending would downgrade a witnessed record to inferred. Named Forget, not delete, because nothing is removed from disk; GLOSSARY gains the term with delete in its avoid-list. Scope guard: without a published output the command refuses — a never-encoded file still needs its encode. buildVersion bumps to 2026-12-03-forget; ledger's soak line now records both confirmations and the #28 fix. The smoke phase drives the operator's exact flow (re-encode, hold, forget: gone from parked and queued, no sidecar, no invocation) — and got its own lesson: macOS bash 3.2 cannot parse the nested-$() quoting the earlier phases avoided, so the path extraction is a top-level assignment.

- **feat: error flashes read as errors; top/bottom reorder buttons (#23, #24)**
  Two dashboard-polish items from the Finish-first-release milestone, one commit because they share the page file. #23: the single flash style was green for everything, so a refusal read as 'nothing wrong' — flash() gains an error variant (red, per the issue's taste leeway; the orange --warn token is a one-line swap if preferred) and every failure path in post() uses it; the page test pins the style's presence so it cannot silently regress. #24: MoveTop/MoveBottom send a pending job's sequence below the minimum or above the maximum of the other pending jobs — boundary-refusing like the single-step moves (already first, already last, or alone in the queue, which is both) — the reorder command gains 'top'/'bottom' directions, and the rows gain double-arrow buttons with the same disabled-at-ends treatment. README documents the extended direction set; buildVersion bumps to 2026-12-02-first-release. The ledger row rides along: milestone items #18/#22-24 fixed on this branch, #20/#21 awaiting operator input, soak checklist stands.

- **feat: re-encode queues behind a running encode, no refusal (#22)**
  The 409 ("already running; cancel it first") made the operator babysit the interface for the one case that has an obvious right answer: the WS3 race fix already gave reset-Enqueue exactly the needed semantics on a running entry — flip to a fresh pending cycle at the back, and the running job's teardown removes only its own running entry, so the cycle survives it and encodes next. Removing the refusal was half the work; the frame had to stay honest, because the queue entry goes pending MID-ENCODE: Running now derives from the tracker (the live truth of what is encoding, and the owner of progress anyway — the queue-status join disappears), and Queued hides a cycle whose source is still in flight, so the file shows once as running with its next cycle waiting, never as "queued" while visibly mid-encode. The smoke initially proved the wrong thing twice over: its wait for "movie encoding" matched the PREVIOUS phase's still-running encode (that phase's own wait passes at encode start, and any progress satisfies a frame-level grep), so the second POST landed on a still-pending entry and no behind-cycle ever existed — journal 14 instead of 15. The wait now pins movie itself in the running array, and the journal count pins that both cycles completed.

- **feat: the awaiting section counts down from the poller's clock (#18)**
  The operator saw files linger in the section longer than the stability window and suspected the UI's refresh rate. The display was never the bottleneck — frames stream every second and the section cleared at the enqueue moment. The real excess is invisible state: the 60s clock restarts on every post-arrival change (downloader mtime touches, renames into place, Sonarr post-processing — each restart buys a full extra window), and on the ro-mount, where fsnotify is the documented-dead path, observation itself lags up to POLL_INTERVAL. So the fix is legibility, not cadence: the stability clock lives in the poller, so the poller now owns the read surface — every awaiting entry carries eligible_in_sec, and the page shows "eligible in ~Ns", so a restart is visible as the countdown jumping back up instead of a mysteriously slow file. Files renamed into place (which fire no change mark at all) become visible too. Planner.PendingRearms retires with its only consumer gone; the re-arm MARK mechanism stays, as queue semantics. The smoke caught the view becoming MORE honest: two waits that used to pass at queued-time now matched at awaiting-time, so they pin "queued":N explicitly — and the operator should know POLL_INTERVAL=1-2s is the config lever for observation lag on the polling-only path.

- **feat: hold and reorder commands; the frame tells the truth about order (ADR 0004)**
  Two new routes compose the primitives exactly as ADR 0003 set the pattern: /api/hold parks a pending job (MarkHeld refuses running — that is Cancel's) and writes the durable half, the held sidecar; the parked list shows "held by operator" and the existing Re-arm releases it by removing the sidecar. /api/reorder is direction-based so the buttons stay trivial; a future drag handle posts the same route. The frame's queued list now renders in dequeue order — FIFO by age with moves applied — replacing the old sort-by-CreatedAt display, so the buttons operate on exactly the order the workers honor; the test pins that display equals dequeue. The page gains up/down controls (boundary buttons disabled client-side, the server refuses races) and a Hold button per queued row. buildVersion bumps to 2026-12-01-queue-control.

- **feat: a hold outranks every rediscovery rule (ADR 0004)**
  One check at the top of OnStable's decision tree, before the skip oracle, the re-arm branch, and the budget restore — any of which would otherwise release the job. This placement is the whole decision: the operator said "do not encode this until I say," and a Sonarr upgrade is exactly the surprise the hold gates, including the while-the-watcher-was-down variant (fingerprint mismatch — no change report ever fired, so guarding only the re-arm branch would have missed it) and the already-completed variant (skip oracle would have swallowed the job into invisibility). Held sources restore as parked with the reason carried, the sidecar survives for the next restart, and the explicit Re-arm command releases by removing the sidecar, flag and all. The package's decision tree doc gains the held row at the top, where the code now classifies it.

- **feat: the sidecar gains the held flag (ADR 0004)**
  The durable half of Hold: FailureRecord.Held, omitted when false so non-held sidecars stay byte-identical to the pre-ADR-0004 format, and legacy sidecars read as unheld with no migration. This flag is what a hold outlasts restarts on — the planner's restore rule keys off it — and what an explicit Re-arm clears, since Re-arm removes the sidecar entirely.

- **feat: FIFO dequeue, manual moves, and hold on the queue (ADR 0004)**
  The ordering half's prerequisite plus the hold's queue semantics, on the owning package. Job gains EnqueueSeq — stamped when a job enters the ready set as a fresh cycle (new, re-armed, restored), preserved across plain rediscovery, which is the same cycle — and Dequeue takes the lowest seq: FIFO by age, replacing map-iteration order that was never a contract while the dashboard displayed an order the queue did not honor. MoveUp/MoveDown swap sequences with the adjacent pending job under one lock, so a worker can never dequeue mid-move; boundaries and non-pending jobs refuse. MarkHeld parks a pending job without spending an attempt and refuses running jobs — an in-flight encode is Cancel's to stop — so a hold can never race a worker that already owns the job. RestoreHeld is the ADR 0002 amendment at the queue level: held restores as parked regardless of budget, the stated exception to the unspent-budget rule. Fresh cycles append: re-arm and reset claim the back of the queue.

- **feat: re-arming state in the frame and page (ADR 0003)**
  Soak feedback, second half: the frame gains a rearming list and count sourced from the planner's pending marks, and the page shows it as its own section between Encoding and Queued — "source changed; will re-encode once stable". Deliberately NOT counted as queued: the stability window exists precisely because the file is not ready, and the queue means ready; the operator's file no longer vanishes from the UI for that whole window, it moves running -> re-arming -> queued. buildVersion bumps to 2026-12-01-web-ui-rearm per the behavior-change rule.

- **feat: the planner exposes its pending re-arms (ADR 0003)**
  Soak feedback: a file that changed mid-encode correctly stopped encoding and re-queued later, but between the cancel and the re-enqueue it was visible only in the console log — the watcher's "will re-process once stable" promise had no read surface, so the dashboard lost the file for the whole stability window. The promise was always backed by state: the planner's unconsumed re-arm marks. PendingRearms lists them (sorted, existence-checked) for the frame's re-arming section. A mark whose source vanished is consumed here rather than listed forever — nothing can report a vanished file stable, and a recreated file re-marks itself via the poller's change event — which also bounds a map that previously kept one dead entry per mid-watch deletion.

- **feat: wire the dashboard into the watcher (ADR 0003)**
  main starts the api server on API_PORT (default 8080) next to the worker pool and composes it from the owning packages; a ListenAndServe failure logs and encoding continues — the dashboard is an observer and never load-bearing. Shutdown order encodes that: workers drain first under SHUTDOWN_GRACE while the operator can still watch, then a bounded 5s apiSrv.Shutdown closes the SSE connections before exit. runJob stamps DurationMs into the completion record from encode start to publish. buildVersion bumps to 2026-12-01-web-ui so docker compose logs identify the build; API_PORT joins the env and config.json surfaces like every other knob.

- **feat: HTTP API and dashboard page (ADR 0003)**
  The operator surface: one embedded page at / (go:embed, vanilla JS, no toolchain), a JSON frame of the whole queue, and SSE at /api/progress streaming that same frame once per second — one derivation, two transports, a ticker read of shared state with zero coupling to the encode path. Commands per the Glossary: Pause/Resume, Cancel (404 when nothing runs, idempotent while the worker owns teardown), Re-arm (queue.Rearm plus the sidecar clear a source-change re-arm does, so a restart cannot resurrect the parked state), and Re-encode (journal-identified, 404/410/409 on unknown/vanished/running, fresh budget, atomic republish). go.mod bumps 1.20 to 1.22 — the minimum for ServeMux method+pattern routing; the image already built on Go 1.24. RelativePath joins the path derivations in discovery: the planner and both command handlers derive input-relative paths from one place. No auth, by decision — the LAN is the trust boundary.

- **feat: promote the in-flight map to a shared tracker (ADR 0003)**
  The in-flight entries (progress, cancel hook, output paths) were a private map in cmd/watcher, built for a dashboard that had no way to read them. ADR 0003 promotes them to internal/inflight: the worker writes, the HTTP API reads, one home for the derivation. The two stop paths share the cancel hook but now stay distinguishable, because their queue outcomes differ by contract: a source-file change (Stop) removes the entry for a fresh re-encode, while an operator Cancel (new) keeps it marked so runJob parks the job with attempts preserved and writes the sidecar — the restart restore path then treats it like any other unspent budget. main.go loses its last piece of manual lock-guarded shared state; the tests pin both cancel contracts.

- **feat: journal durations and enumeration (ADR 0003)**
  The dashboard's metrics decision: counts plus per-job encode durations with a rolling average (ADR 0003). DurationMs is one additive field, omitted when zero, so inferred completions keep the pre-ADR-0003 line format byte-identically and legacy lines read as zero — unknown, not wrong, no migration. Recent(n) walks the in-memory append order backwards to give the history view newest-first, bounded by the caller.

- **feat: queue snapshot, pause, and operator cancel (ADR 0003)**
  The dashboard's read surface starts at the queue, its owning package (ADR 0003: one derivation, one home). Snapshot returns copies split by ready/parked set so the HTTP layer can never mutate queue state by reading it. Pause blocks Dequeue — workers finish in-flight encodes, then start nothing new — and is deliberately memory-only: a fresh Queue after restart is never paused, per the Glossary. MarkCancelled parks without spending an attempt: operator Cancel preserves the budget, unlike a failure (increments) and a source-change cancel (resets), so a cancelled job is re-armable with whatever budget remained.

- **feat: wire durable state into the watcher (ADR 0002)**
  The poller now reports stable files to the discovery planner instead
  of enqueuing directly; the worker persists outcomes it used to drop:

  - journal opened at startup (fatal on error: a watcher that cannot
    read its own journal would silently re-encode the whole library);
  - success appends a witnessed completion carrying the source
    fingerprint captured at encode start, and clears the sidecar at
    the FINAL output path — the old Remove pointed at the .processing
    staging copy, where no sidecar was ever written (silent no-op);
  - failure (encode or invocation) writes the sidecar with the
    post-increment attempt budget at the final output path;
    source-change cancel writes neither sidecar nor journal (README
    contract, now pinned by a test);
  - onChange feeds the planner, so a changed source re-arms on its next
    stable report — fixing the never-called queue.Rearm gap while
    durable parked state lands in the same change (a parked job with
    no re-arm would outlive restarts forever);
  - HISTORY_MAX_ENTRIES config (default 10k) with env + config.json
    plumbing, mirroring the existing keys.

  Integration-tested against fake ffprobe/HandBrakeCLI through runJob
  itself: success journals + publishes + skips after a simulated
  restart (fresh queue, reopened journal); failure parks and restores
  parked across restart; cancel leaves no failure record.

  buildVersion bumped: docker compose logs must distinguish this
  behavior change from the absorb build.

- **feat: durable-state decision tree for stable files (ADR 0002)**
  The discovery planner is the single seam between the poller and the
  queue. Each stable file is classified once: journal skip (output
  exists + recorded fingerprint matches), inferred-completion bootstrap
  (pre-journal output: record current fingerprint, skip once), sidecar
  restore (attempt budget preserved; spent budget parked; backoff
  fresh), re-arm (source changed), or fresh enqueue.

  The re-arm trigger has two arms, deliberately:
  - the poller's change report covers upgrades that happen while the
    watcher runs;
  - a journal fingerprint MISMATCH covers upgrades that land while it
    is down — no event ever fires for those, and without this arm the
    stale output would skip forever.

  Re-arm clears the sidecar alongside the attempt budget: no failure
  record survives against the new source, or a restart would restore
  attempts the operator believed reset.

  OutputName centralizes the input-rel -> .m4v output mapping so the
  staging path, final path, and journal keys cannot drift apart (the
  drift class ADR 0001 was written for).

  Not yet wired into the watcher; main follows.

- **feat: sidecar records carry their source path**
  FailureRecord gains source_path so a .failed sidecar next to a final
  output is self-describing — the restoring side rediscovers the source
  via the poller, but humans tailing a media library and the future
  dashboard read the mapping straight from the file. The schema is free
  to change: no sidecar was ever written before this workstream (ADR
  0001 noted the package was never wired).

  Also pins state's contract with its first tests: atomic Save leaves
  no .tmp, Load distinguishes absent (ErrNotExist) from corrupt (error),
  Remove is idempotent.

- **feat: queue restores a job's durable failure state**
  RestoreFailed seeds a discovered job from its .failed sidecar:
  attempt count and last error preserved, parked when the budget is
  spent, pending otherwise (backoff starts fresh per ADR 0002). Jobs
  the queue already tracks are left alone — rediscovery must never
  demote a running job.

  queue_test.go also pins the pre-existing semantics the durable-state
  work leans on: dedupe by source path, attempt preservation across
  plain re-enqueue vs reset on re-arm, parking at maxAttempts, and that
  a plain enqueue cannot revive a parked job (only re-arm may).

- **feat: append-only JSONL completion journal (ADR 0002)**
  One record per completed encode at <output>/.history.jsonl: the
  source's path/size/mtime captured at encode time plus a witnessed
  flag, per docs/adr/0002. The record is the skip oracle's store —
  Record.Matches compares a discovered source against its recorded
  fingerprint.

  - Append-only on the hot path: completions are pure appends; the
    cap prune (HISTORY_MAX_ENTRIES, default 10k) rewrites atomically
    via write-tmp+rename, keeping the newest entries, and also fires
    at load when a shrunken cap meets an oversized file.
  - Torn-tail tolerant: a crash mid-append leaves a partial final
    line; load skips it with a warning instead of refusing to start.
  - In-memory index is last-wins per output path (a re-encode
    supersedes its earlier completion).

  No wiring yet; the discovery decision tree follows.

- **feat: run encodes through the Go Selection; absorb hbbatch's pipeline**
  The encoder now owns the whole per-file pipeline hbbatch used to run:
  ffprobe probe, Selection, HandBrakeCLI argument construction, live
  output streaming, work-result masking, and bounded excerpting.

  - The shell exit-code contract becomes the internal Result struct:
    probe/no-audio/missing-input are skips, HandBrakeCLI exit codes map
    0=success / 1=skip (the old contract) / else failure, and non-zero
    exits carrying "libhb: work result = 0" are masked to success (as
    both sides previously did).
  - Live progress: HandBrakeCLI's carriage-return stream is parsed as it
    arrives; the percentage lands on the in-flight job entry and the last
    observed frame on Result.LastProgress for failure logs. The flood is
    never accumulated or logged — SummarizeOutput still bounds excerpts.
  - hbbatch's umask 002 contract is preserved via syscall.Umask at
    watcher startup.
  - DRY_RUN now reports as a skip instead of a phantom success (the old
    path logged a failed publish for a file that was never written).
  - Misconfiguration is visible: a missing HandBrakeCLI is a failure that
    burns attempts instead of hbbatch's silent exit-1 skip.
  - HBBATCH env/config plumbing removed; HAND_BRAKE drives HandBrakeCLI
    directly. Elapsed time returns to the encode logs.

  Integration-tested against a fake ffprobe and a fake HandBrakeCLI
  (streaming, masking, progress, dry run) on top of the selection golden.
  hbbatch itself is removed in the next commit.

- **feat: port hbbatch Selection policy to Go, verified against a bash oracle**
  Characterization-first, per docs/adr/0001: testdata/oracle.sh extracts
  the selection functions from the LIVE hbbatch script and runs them over
  ten fixture probes, producing golden.txt. The golden test then proves
  the Go port decides identically, quirks included:

  - jq's alternative operator does not fall through on empty strings, so
    a present-but-empty language or title tag wins (case_10)
  - "en-US" is not English-equivalent ("en us" matches no arm) while
    "English SDH" is (case_09)
  - language case-arm order: suffix "*english" beats the regional prefix
    arms (case_08/case_09)
  - forced-only subtitles are rejected on the no-English-audio path, which
    wants a full English track instead (case_05)
  - no-audio files skip (ErrNoAudio), mirroring hbbatch's NO_AUDIO

  No wiring yet: hbbatch still drives encodes until the encoder follows.

- **feat: add PID and GID control**

- **feat: add debugging to the poller**


### Fixed

- **fix: the wizard verifies PATs at the registry auth service, not the Hub API (#31)**
  Operator soak caught a false rejection: a valid Read & Write token — proven by a manual docker login — was refused by the wizard's verification because it checked the Hub REST API (hub.docker.com/v2/user/), which is the wrong verifier for personal access tokens: the v2 API authenticates passwords, but PATs 401 there even when the registry accepts them. The check now hits auth.docker.io/token with the pull,push scope for the published image — the exact endpoint docker login and docker push authenticate through, so the wizard's verdict matches what the credentials will actually do. The token-patrol URL also moves to the operator-provided app.docker.com form (https://app.docker.com/accounts/<user>/settings/personal-access-tokens), parameterized on the username the wizard now asks for first, so the script stays re-runnable for any account.

- **fix: SVG icons and press-aware rendering (#26, #27)**
  Two browser-side soak bugs, one commit because they share the page. #26: the double-triangle codepoints rendered as a golf hole and a boat on the operator's box — the classic missing-glyph fallback for U+23EB/U+23EC — so the four reorder buttons now draw inline SVG (currentColor keeps the disabled/hover styling); the single arrows convert too, since they are one font substitution away from the same bug. #27: Hold clicks did nothing — no flash, no request — because render() reassigned innerHTML every SSE frame unconditionally, destroying the DOM mid-press; the click dispatched on the common ancestor, never the button, and the delegated listener saw nothing. curl cannot catch this class, which is why every server-side check was green. setHTML now only touches the DOM when the rendered HTML actually changed (steady-state frames rebuild nothing), and render defers to pointerup while a press is active, so the element a click starts on is the element it lands on. buildVersion bumps to 2026-12-02-soak-fixes; the ledger's milestone list covers #18/#22-27.

- **fix: first observation adopts the file's mtime; awaiting lists only in-window entries (#25)**
  The operator's soak caught the startup flood: every discovered file — completed ones included — appeared in Awaiting stability with a fresh countdown, because first observation stamped a fresh clock (stableAt=now) and the section listed every unenqueued entry. That made the section claim a state long-completed files are not in — the same lie-class it was built to remove — and it delayed the startup scan's first report behind a phantom window. The file's mtime IS its stability record: first observation now adopts it (clamped for zero/future metadata), so a long-unchanged file is immediately eligible, reports on the first flush tick, and never parks in the section; live-observed changes keep restarting the clock at now. Belt and braces: Awaiting() lists only entries genuinely inside their window, so even the sub-second flush lag cannot display an already-eligible file. The poller gets its first test file pinning all of it, and the smoke asserts the section is empty right after the restart scan.

- **fix: the limbo section is 'awaiting stability', not 're-arming' (#17)**
  The operator's soak observation was mechanistically right, not just aesthetically: a newly added file still copying into the input tree fires the same change reports as a Sonarr upgrade (every growth observation calls onChange, setting the same planner mark), so first-time files sat in a section titled Re-arming with the subtitle 'will re-encode once stable' — half of it false for them. The section's actual content is 'a discovered source inside its stability window', so it now takes its name from vocabulary the GLOSSARY already owns: Awaiting stability, with the subtitle 'still changing; will encode once stable' — true for copies and changes alike. The frame key follows the counts family (awaiting, joining queued/running/parked/skipped); the mechanism names stay honest (Planner.PendingRearms still returns re-arm marks, the same split as MarkCancelled vs the parked UI state). README and GLOSSARY now say the section lists newly-arrived files too. Rejected names: 'incoming' (vague, collides with nothing but says nothing), 'settling' (suggests the watcher is doing the settling), keeping 're-arming' with a redefinition (stretches the queue's re-arm action — a fresh-budget re-enqueue of a known job — over first-time files it never meant). buildVersion bumps to 2026-12-02-awaiting-stability.

- **fix: command buttons ride data-attributes, not inline JS (#16)**
  The soak found Re-encode dead on a previously encoded video; the code inspection found the whole class. Every path-bearing button (Cancel, Hold, reorder, Re-arm, Re-encode) interpolated file paths into single-quoted JS inside onclick attributes, and esc() escapes for HTML contexts, not JS strings — a title like Don't Look Up terminated the handler's string at render time, so the click fired no request at all. No HTML-escaping scheme can fix that: the attribute decoder runs before the JS engine, so an entity-encoded apostrophe decodes back into the same broken string. The buttons now carry data-cmd/data-path attributes and one delegated listener hands dataset values to post() — any path travels as data, never as code. The page test pins the shape (no onclick-built commands, all five data-cmds present), and the smoke gains an apostrophe-named file driving encode → history → re-encode end-to-end, pinning the server side of the same name class the synthetic smoke names could never hit. buildVersion bumps to 2026-12-02-command-buttons.

- **fix: a re-armed source must survive the old job's teardown**
  A pre-existing race, exposed by the dashboard soak and made deterministic by the smoke's slow-teardown fake: when a source changes mid-encode, the poller's re-arm Enqueue can land before the killed encode finishes winding down — it refreshed the running entry's paths and budget but left it running — and the teardown's MarkDone, keyed only by source path, then deleted that fresh cycle. With the re-arm mark already consumed, the file existed in no state at all until some later filesystem event happened to re-mark it: lost from the queue, from the counts, and from the UI, returning only by accident. Two queue changes close it: Enqueue(reset) claims a running entry back to pending immediately (a fresh cycle the dying worker must not consume), and MarkDone removes only the RUNNING entry — a pending replacement survives the old job's exit. The unit test pins the exact interleaving the smoke log showed: re-arm lands first, teardown second, the fresh job dequeues after.

- **fix: heartbeat proves poller-loop liveness; unify staging dir name**
  - Heartbeat is now written by the poller's own loop (immediately at
    startup, then every POLL_INTERVAL) instead of an independent ticker
    goroutine, and the healthcheck verifies freshness (find -mmin -2)
    instead of mere existence, so a stalled discovery loop goes unhealthy
    within ~2 minutes.
  - Unify the staging directory name on .processing: the poller's ignore
    check and the glossary still said .inprogress.
  - README: match the healthcheck example; fold the "Queue dashboard /
    metrics" roadmap bullet into "Web UI / HTTP API".

- **fix: add log line for software version**

- **fix: GLM takes a stab at the bugs**

- **fix: correct directory permissions issues**

- **fix: yet one more watcher fix for exit codes**

- **fix: handle hb CLI exit code 2 more correctly**

- **fix: remove </dev/null from handbrake call**

- **fix: additional debug logging**

- **fix: rejigger ownership handling**

- **fix: encode loop and hbbatch uid/gid**

- **fix: use .processing directory, remove partially processed files**

- **fix: missing wiring to run hbbatch**

- **fix: add debugging and input file check to hbbatch**

- **fix: add PATH to hbbatch env, better logging**

- **fix: output directory specification**

- **fix: address stale fsnotify in ro mount**

- **fix: correct .gitignore leaving out watcher/internal/config**


### Documentation

- **docs: record workstream 7 decisions as ADR 0007**
  Issue #19 sequenced as workstream 7, decomposed per the operator's explicit instruction into sub-issues #30 (workflow), #31 (operator-manual credentials), #32 (adoption docs), with the design settled: v*-tag-triggered (the tag is ADR 0005's gate output, so the workflow publishes rather than re-gates), davexre/handbrake-batch private CPU-only, vX.Y.Z plus latest, amd64 only, and plain docker build/push steps — stdlib-first CI, the same reasoning that chose net/http over a router. GPU stays a local build (doubling HandBrake-from-source CI time for one deployment loses); arm64 waits for an arm deployment; the workflow deliberately fails until #31's credentials exist, because its first real fire is v1.0.0 and that should not happen unprovisioned.

- **docs: mark workstream 6 merged in the ledger**
  Operator soak confirmed the default-preset build and PR #33 merged 2026-12-03 — git's rename detection tracking the old ReBurn file to default-preset.json at 98% similarity is its own corroboration of ADR 0006's byte-identical-except-the-name claim. Row 6 flips to Merged; recorded directly on main per the no-trailing-branch bookkeeping pattern.

- **docs: workstream 6 soak confirmation in the ledger**
  Operator confirmed the default-preset build encodes correctly against their library (2026-12-03) — the byte-identical-parameters claim from ADR 0006, verified the only way that matters: a real file landing visually identical. Row 6 awaits the merge.

- **docs: record workstream 6 decisions as ADR 0006**
  Issue #21 sequenced as workstream 6. Reading the shipped ReBurn preset reframed the question: it encodes at a 480p ceiling, RF18, forced 29.97 CFR — parameters the operator's whole library shares. The operator's call was deliberate conservatism on every axis: keep the 480p parameters (library consistency over modernization — a re-authored target stays available as a one-file future decision), keep the two-slot AC3+AAC audio layout (the Selection policy's duplication contract, so zero code change), and the stable name 'handbrake-batch default' with no target baked in — the naming decision the 480p decision immediately vindicated. ReBurn leaves the repo; a contract test pins the preset/code seam so the layout cannot silently drift again.

- **docs: mark workstreams 4 and 5 merged in the ledger**
  Operator soak passed and both workstreams merged 2026-12-03 via PR #29 — the stacked branch structure meant one rebase-merged PR carried both: workstream 4 (queue control: Hold, Forget, FIFO + manual ordering, plus the milestone's soak-fix batch through #28) and workstream 5 (the release process). Rows 4 and 5 both cite #29 for exactly that reason. Recorded directly on main: no trailing branch exists to carry it, and the ledger cannot tell cold starts that merged workstreams are still soaking — the same rationale as the workstream-3 merge bookkeeping.

- **docs: record workstream 5 decisions as ADR 0005**
  Issue #20 sequenced as workstream 5 (per the AGENTS.md rule: sequencing closes the issue) with its four decisions answered by the operator: a release is a gated tag — clean main, full suite, annotated semver tag; the changelog is generated from commit bodies since the last tag (the repo already writes commit bodies as rationale, so the changelog maintains itself); the tag and the buildVersion date-string stay distinct identities, tied per release by the changelog — the date-string convention just spent a week pinpointing exact builds in every soak report, and replacing or dual-stamping it buys nothing; and the first release is v1.0.0 from main once queue-control merges, with semver policy stated in the README (fixes patch, features minor, contract changes major). Docker Hub publishing is deliberately left to issue #19, whose text literally consumes this process ('publishing when a new release is created'). The branch stacks on queue-control rather than main: workstream 5's first use requires workstream 4 merged, and parallel ledger-row appends on two branches would be a self-inflicted merge conflict.

- **docs: milestone items #20/#21 deferred by the operator**
  The operator's call on the two decision-heavy milestone items: both are enhancements, not bugs, and are skipped for now — they stay open in the Finish-first-release milestone, unscheduled, rather than closing or moving to the parking lot. The ledger now says deferred so a cold start does not treat them as awaiting input. The milestone's four bug-shaped items (#18, #22, #23, #24) are fixed, closed, and pushed on queue-control at build 2026-12-02-first-release.

- **docs: workstream 4 soak progress in the ledger**
  The operator confirmed the queue-order buttons work on real files (2026-12-02) — recorded as partial soak state, because conversation evaporates and the ledger is the status source of truth. One caveat travels with it: the #16 fix rewired every command button from inline onclick to the delegated data-cmd listener, so a confirmation made on the earlier queue-control build certifies the old code path; the remaining soak should happen on build 2026-12-02-awaiting-stability, where one reorder click re-certifies the new path. Outstanding before merge: Hold end-to-end (park, source upgrade does not release, Re-arm runs it), a held job across a restart, the #16 re-encode re-test on the originally-dead video, and the #17 section check on a newly copying file.

- **docs: record workstream 4 decisions as ADR 0004**
  Queue control sequenced from the parking lot (issues #9, #10 — both soak-born, both touching the queue's semantics and its operator commands, hence one workstream). The seven answers: Hold outlasts restarts (additive sidecar 'held' flag; ADR 0002's restore rule gains a held branch — held restores as parked regardless of budget — stated as an explicit amendment, not a quiet override); held jobs present in the parked list with 'held by operator' and release via the existing Re-arm; and the operator's deliberate override of my consistency recommendation: Hold blocks re-arm. A Sonarr upgrade does not release a hold — only an explicit Re-arm does. That is the load-bearing decision: it splits Hold from Cancel (stop this run, re-arms on its own) and makes 'until I say' mean something, gating exactly the surprises a hold exists for. The ordering half: the queue becomes FIFO by age — today Dequeue is map-random while the dashboard displays an order the queue does not honor, so this is the deterministic prerequisite and a behavior change in its own right — then up/down buttons over a reorder command (the drag handle joins later on the same command), session-scoped like Pause, fresh cycles appending. Design notes stay in the closed issues; the ADR and this ledger carry the decisions from here.

- **docs: mark workstream 3 merged in the ledger**
  Operator soak passed (2026-12-01) and PR #14 — the Web UI workstream, including the re-arm visibility state and the queue teardown race fix from soak feedback — merged to main. Recorded directly on main rather than riding a trailing branch: none is in flight (sequencing the next workstream was deliberately deferred until this one closed), and the ledger cannot tell cold starts that a merged workstream is still awaiting its soak. The trailing-branch pattern resumes with the next workstream's branch.

- **docs: the parking lot is GitHub Issues (label parking-lot)**
  The operator's call over a docs/backlog.md, and the right one: unsequenced ideas get real parking-lot UX — close-on-ship, comments as the decision log, zero doc churn per idea — while the in-repo recovery path keeps only what it needs (ADRs carry decisions; issues carry not-yet-decisions). Cold-start discovery is the one real risk of parking ideas outside the repo, so AGENTS.md now instructs every future session to check open parking-lot issues, and README + the ledger point at the label instead of keeping their own copies. The three former README roadmap bullets migrated to issues #11-#13 so there is exactly one list; the two soak-born queue-control ideas (#9 Hold, #10 manual ordering) carry their design constraints and open questions in the issue bodies — including the fact that queue ordering has a prerequisite: Dequeue is map-random today, so the queue needs a defined order before anything can be reordered.

- **docs: the dashboard in the README; compose publishes the API port**
  Documents the operator surface next to the durable-state section it reads: the endpoint table, the command semantics with their restart caveats (cancelled jobs restore their remaining budget like any failure state; skipped counts are process-lifetime telemetry; pre-build completions show unknown durations), and the explicit no-auth LAN-only trust model so widening exposure is a knowing act. compose publishes "${API_PORT:-8080}:8080" — Docker binds published ports on all interfaces by default, which is exactly why the trust assumption is written down. Web UI leaves the roadmap; it shipped.

- **docs: mark workstream 2 merged in the ledger**
  Operator soak on real files passed (2026-12-01) and durable-state merged to main as PRs #7 and #8. Recorded here rather than on main directly, following the pattern the repo already set: WS1's merge status shipped with the trailing durable-state branch (the cold-start artifacts commit), so WS2's rides web-ui and lands with WS3's PR.

- **docs: record workstream 3 decisions as ADR 0003**
  The seven open questions in the workstream ledger are answered and recorded: stdlib net/http (go.mod bumps from 1.20 for ServeMux pattern routing; the image already builds on Go 1.24), SSE for live progress (a one-way stream carried by stdlib Flusher with EventSource reconnect), no auth (LAN-only trust model — a token stays an additive env var if exposure ever widens), counts + per-job encode durations as the metrics (one additive journal field; pre-existing entries read as zero, no migration), ports "${API_PORT:-8080}:8080" in compose, the read surface on the owning packages (queue snapshot, journal enumeration, in-flight map promoted out of cmd/watcher — one derivation, one home, the ADR 0001 rule), and an embedded static page via go:embed (no node toolchain).

  Already decided going in and restated in the ADR: the dashboard's commands are Pause (not remembered across restarts), Cancel, and Re-encode per the Glossary, and it reads state that is durable by design — ADR 0002 was this workstream's prerequisite, which is why this branch stacks on durable-state rather than main.

  Doc-only commit: compose, README, and code land with the implementation as their own commits, per the behavior-change rule.

- **docs: cold-start artifacts for the agent handoff**
  Four additions so a fresh session picks up the arc from the repo
  alone, in the order it should read it:

  - AGENTS.md — auto-loaded by agents: cold-start read order, the
    ADR-per-workstream and commit-rationale conventions, and the
    verification culture (characterization-first, fake-binary
    integration, process smoke, operator soak). A map to the other
    docs, not a second README.
  - docs/workstreams.md — the status ledger: workstream 1 merged
    (ADR 0001, PR #6), workstream 2 on this branch awaiting soak
    (ADR 0002, PR #7), workstream 3 (Web UI) not started, with its
    open decisions listed as questions to ask, never to guess: HTTP
    surface, dashboard transport, auth, metrics scope, port
    exposure, and the read surface the packages still lack (no queue
    snapshot API, no journal enumeration; live progress sits in a
    private map in cmd/watcher/main.go, built for the dashboard).
  - GLOSSARY: Fingerprint (journal's size+mtime at encode time) and
    Backoff (2^attempt minutes, fresh after restart while attempts
    persist) — both coined into hard use by workstream 2.
  - README: roadmap section now points at the ledger.

- **docs: durable state in the README; add the process-level smoke test**
  README: skip check becomes a numbered step (journal-driven, matching
  GLOSSARY's Skip); failure handling documents sidecars at the FINAL
  output path and the re-arm semantics; new 'Durable state and
  restarts' section (journal cap, sidecar restore, backoff-fresh
  restarts, what deleting the journal means); the Sonarr section gains
  the while-down upgrade case — the journal fingerprint catches it on
  the next startup scan. Config table and directory tree gain
  HISTORY_MAX_ENTRIES and the journal/discovery packages.

  scripts/smoke-durable-state.sh: drives the real binary against
  fake HandBrakeCLI/ffprobe through four fresh processes — encode,
  restart-skip, upgrade-while-down re-encode, skip on the new
  fingerprint — and asserts the journal contents. Run before a soak;
  it caught a leaked watcher in this very session.

- **docs: domain vocabulary and ADRs for the Web UI plan**
  GLOSSARY: add Pause, Cancel (operator) vs Source-change cancel,
  Journal, Re-encode, and Witnessed/Inferred completion; redefine Skip
  as the journal-driven check; drop the hbbatch reference from Worker.

  ADRs: 0001 absorb hbbatch into the watcher (behavior-preserving,
  standalone batch mode dropped); 0002 durable state via .failed
  sidecars plus the JSONL completion journal (journal doubles as the
  skip oracle, with inferred-completion bootstrap).


### Internal

- **test+docs: hold and reorder end-to-end; Hold named; ledger status**
  The smoke drives the whole ADR 0004 contract at process level: a held queued job waits out its peers AND a Sonarr-style upgrade of its own source (only Re-arm runs it); a manual reorder is honored by the workers, proven by the fake's per-source run log; and a held job held across a restart restores as parked — never encoding — until re-armed. The order phase initially flaked on its own assumption: three files dropped at once enqueue in map-random discovery order, so moving the last-named one 'up' intermittently meant moving the already-first job. The phase now drops files one at a time, waiting for each enqueue, pinning the one nondeterministic thing it depended on — the same lesson the journal-key fix taught. README documents the two commands, the amended restore rule where the original is stated, and the hold exception in the Sonarr section; GLOSSARY names Hold, with Cancel in its avoid-list because the two get confused exactly when it matters. Ledger row 4: implementation complete on queue-control, awaiting operator soak.

- **test+docs: pin the mid-encode source change end-to-end; re-arming named**
  The smoke gains the operator's exact scenario: a file overwritten mid-encode (Sonarr-style) must show as re-arming in the frame, write no sidecar, and re-encode once stable — the phase failed before the queue race fix and passes after, so the fix stays pinned at process level. Downstream expectations shift for the extra file (restart skips 3, journal has 4 entries). The README documents the re-arming surface in the endpoint table, the command semantics, and the Sonarr section; GLOSSARY names the state so the UI, docs, and future work share one word for it — the action stays Re-arm, the limbo is Re-arming.

- **test: process-level smoke for the dashboard; ledger status**
  The ADR's verification promise: a process-level phase that curls a running watcher. One process drives the whole operator loop — page, frame, SSE, pause (a dropped file waits), resume (encodes and publishes), cancel (parks with the sidecar written), re-arm (fresh budget, finishes), restart (startup scan skips both files on the journal oracle and the skipped count shows in the frame), and re-encode (a completed job encodes again by command). Two script bugs surfaced and are now pinned in it: pipefail turns curl --max-time's success-path exit 28 into a failure, so the SSE window is captured before asserting; and journal keys are Go-cleaned paths, so the re-encode takes its output_path from /api/history exactly as the dashboard does rather than hand-building it (a trailing-slash TMPDIR made the hand-built key miss). Ledger row 3 moves to awaiting operator soak.

- **refactor: one home for the output-path derivations; skip counter**
  FinalOutputPath and ProcessingOutputPath join OutputName in discovery so the planner, the worker, and (next) the HTTP API's re-encode and re-arm handlers all derive staging and final paths from one place — four callers was exactly the cross-boundary drift AGENTS.md exists to prevent. Behavior-identical adoption in the planner and runJob. SkipCount is the dashboard's skipped metric (ADR 0003): the planner owns the skip decision, so it owns the count; cumulative since process start by design, since a restart re-evaluates and re-counts the tree.

- **chore: remove hbbatch; the watcher is the transcoder**
  Deletes the shell script per docs/adr/0001. Its final state — the
  source the Selection golden was characterized against — is retrievable
  as "git show b990640:hbbatch".

  - Dockerfile: drop the hbbatch COPY and the jq runtime dependency
    (only the script's selection parsing needed it).
  - README: transcode step, directory tree, Sonarr cancellation, and
    preset notes now describe the in-process Selection policy and
    HandBrakeCLI invocation.
  - oracle.sh is deleted with its source; golden.txt stands as the
    frozen characterization contract and the Go test keeps enforcing
    it (see the provenance note in golden_test.go).

- **style: gofmt the watcher tree before the hbbatch absorption**
  Mechanical formatting only (struct-field alignment); no behavior
  change. Isolates formatting noise from the Selection port diff.

- **debug: add additional debug logging**

- **Fix Go builder stage: copy source before go mod download**
  Copy all watcher source files into the builder image before running
  go mod download and go build. Previously go mod download ran with only
  go.mod/go.sum present (no .go files), which caused Go to fail resolving
  local module packages during the subsequent go build step with
  'package ... is not in std'.

- **Handle source file changes mid-encode (Sonarr quality upgrades)**
  Detect when an enqueued/encoding source file changes on disk (e.g. Sonarr
  replacing a file with a higher-quality encode after stabilization), signal
  the in-flight hbbatch/HandBrakeCLI process to stop via the per-job context,
  remove partial output, and let the poller re-enqueue the file once it
  re-stabilizes as a fresh job (attempts reset).

  - poller: track enqueued files and fire an onChange callback when a tracked
    file's size/mtime changes (fsnotify + polling fallback).
  - watcher: maintain an in-flight encode registry (sourcePath -> cancel func);
    onChange cancels the in-flight encode context. The worker treats context
    cancellation as a re-process trigger, not a failure (no mark-failed/park,
    no .failed sidecar).
  - README: document the Sonarr upgrade handling behavior.

- **Add full docker compose example to README**
  Document every compose option in use: GPU and HANDBRAKE_REF build args,
  all watcher environment overrides, read-only input/output/config mounts,
  /dev/dri device passthrough, and the heartbeat healthcheck, plus the
  matching docker compose up/logs/ps workflow.

- **Fix runtime image: add missing shared libraries for HandBrakeCLI**
  Add runtime dependencies (ffmpeg/ffprobe, jq, ca-certificates,
  libjansson4, libturbojpeg0, libbluray2, libdvdnav4) to the Debian
  slim runtime stage so HandBrakeCLI starts without missing shared
  library errors. VAAPI drivers installed when GPU=1.

  Also add supporting project files:
  - Dockerfile (multi-stage: Go watcher builder + HandBrake source
    build + slim runtime)
  - docker-compose.yml with healthcheck
  - README, GLOSSARY, .env.example, reference preset JSON
  - .gitignore (excludes .DS_Store and local input/output/config)
  - watcher Go daemon (cmd + internal: config, poller, queue, encode,
    state)

- **initial commit**
