#!/bin/bash
# Process-level smoke test for the dashboard and HTTP API (ADR 0003).
# Drives the real watcher binary against fake HandBrakeCLI/ffprobe and
# exercises the operator surface over HTTP, the way an operator would:
#
#   run 1  page + frame + SSE   the dashboard reads real queue state
#          pause               a file dropped while paused stays queued
#          resume + encode     the file publishes and journals a duration
#          cancel              the in-flight encode parks with its
#                              budget kept and a sidecar written
#          re-arm              the parked job finishes with a fresh budget
#          source change       a file overwritten mid-encode (Sonarr
#                              upgrade) shows as awaiting stability —
#                              never vanishing — then re-encodes once
#                              stable
#   run 2  restart             the startup scan skips both completed
#                              files (journal oracle) and the skipped
#                              count shows in the frame
#          re-encode           a completed job encodes again by command
#          apostrophes         a file whose name carries a ' encodes,
#                              journals, and re-encodes by command
#                              (issue #16: the inline-JS buttons died
#                              on exactly this name class)
#          re-encode behind    re-encoding a source WHILE it encodes
#                              queues a second cycle behind it, no
#                              refusal (issue #22)
#          hold               a held queued job waits out its peers
#                              AND a source upgrade; only Re-arm runs it
#          order               queued files encode FIFO, and a manual
#                              reorder is honored by the workers
#          forget             a held re-encode cycle is dropped and
#                              stays dropped — no sidecar, no
#                              resurrection (issue #28)
#   run 3  held restart        a held job restores as parked, never
#                              encoding, until re-armed
#
# Usage: scripts/smoke-web-ui.sh   (from anywhere in the repo)
#        SMOKE_API_PORT=18080 can override the API port.
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
# Normalize the temp base: a TMPDIR with a trailing slash would otherwise
# produce a double slash inside every path — harmless to the kernel, but
# journal keys are Go-cleaned paths, so string comparisons against
# hand-built paths would silently miss.
BASE="${TMPDIR:-/tmp}"; BASE="${BASE%/}"
TMP="$(mktemp -d "$BASE/wt-smoke-ui.XXXXXX")"
IN="$TMP/input"; OUT="$TMP/output"; CFG="$TMP/config"
API="${SMOKE_API_PORT:-18080}"
mkdir -p "$IN" "$OUT" "$CFG"
cleanup() {
  kill -TERM ${WPID:-0} 2>/dev/null || true
  [ "${SMOKE_KEEP:-0}" = "1" ] || rm -rf "$TMP"
}
trap cleanup EXIT

FIXTURE="$(ls "$REPO"/watcher/internal/selection/testdata/case_01_*.json | head -1)"

# fake ffprobe: prints the fixture regardless of input.
cat > "$TMP/ffprobe.sh" <<EOF
#!/bin/sh
cat "$FIXTURE"
EOF
chmod +x "$TMP/ffprobe.sh"

# fake HandBrakeCLI: counts invocations and logs which source each run
# encodes (the order phase asserts on that log), streams a progress
# frame, sleeps long enough to be observably in-flight, writes the -o
# output, "succeeds".
cat > "$TMP/handbrake.sh" <<'EOF'
#!/bin/sh
out=""; in=""; prev=""
for a in "$@"; do
  if [ "$prev" = "-o" ]; then out="$a"; fi
  if [ "$prev" = "-i" ]; then in="$a"; fi
  prev="$a"
done
echo "run $in" >> "$HBLOG"
printf '%s\r' 'Encoding: task 1 of 1, 50.00 % (x fps)'
sleep 4
echo 'libhb: work result = 0'
[ -n "$out" ] && : > "$out"
exit 0
EOF
chmod +x "$TMP/handbrake.sh"

# Orchestrator-level env (ADR 0013): the port and the config locator
# stay env — every behavioral knob moves into config.json below,
# because the smokes model the canonical deployment. HBLOG is
# fake-binary plumbing, not a watcher knob.
export HBLOG="$TMP/hb.log"; : > "$HBLOG"
export API_PORT="$API"

# The startup gate (ADR 0008) refuses to start without a preset
# HandBrakeCLI can load; running the real one also exercises the real
# audio-slot translation on every fake-binary invocation.
cp "$REPO/default-preset.json" "$CFG/preset.json"

# The watcher's knobs, config.json-shaped (ADR 0013).
cat > "$CFG/config.json" <<EOF
{
  "PRESET_FILE": "$CFG/preset.json",
  "HAND_BRAKE": "$TMP/handbrake.sh",
  "FFPROBE": "$TMP/ffprobe.sh",
  "STABILITY_SECONDS": 1,
  "POLL_INTERVAL": "300ms",
  "MAX_ATTEMPTS": 2
}
EOF

run_watcher() {  # run_watcher <logfile>
  "$TMP/watcher" -config-dir "$CFG" -input-dir "$IN" -output-dir "$OUT" >> "$1" 2>&1 &
  WPID=$!
}

wait_for() {  # wait_for <condition-cmd> <desc>
  for _ in $(seq 1 90); do
    if [ "$(eval "$1")" = "yes" ]; then return 0; fi
    sleep 0.5
  done
  echo "FAIL: timed out waiting for: $2"; return 1
}

invocations() { wc -l < "$HBLOG" | tr -d ' '; }
frame() { curl -s "http://127.0.0.1:$API/api/queue"; }
post() {  # post <path> <json> <want-substring>
  curl -s -X POST -H 'Content-Type: application/json' -d "$2" "http://127.0.0.1:$API$1"
}

echo "== build =="
(cd "$REPO/watcher" && go build -o "$TMP/watcher" ./cmd/watcher)

echo "== run 1: dashboard up =="
run_watcher "$TMP/run1.log"
wait_for 'curl -s -o /dev/null -w "%{http_code}" "http://127.0.0.1:$API/api/queue" | grep -q 200 && echo yes || echo no' "API to serve /api/queue"
# ADR 0013's pin: the smoke models the canonical config.json
# deployment — zero deprecation warnings in the log.
[ -z "$(grep "deprecation:" "$TMP/run1.log" || true)" ] \
  || { echo "FAIL: the smoke set a deprecated env knob:"; grep "deprecation:" "$TMP/run1.log"; exit 1; }

curl -s "http://127.0.0.1:$API/" | grep -q "handbrake-batch" \
  || { echo "FAIL: dashboard page missing"; exit 1; }
# The v1.5.0 usability surface (ADR 0015), pinned structurally at
# process level: completions above startup skips (#57), the header
# filter with its reorder honesty (#56), and the section panes
# (#55). Behavior itself is the operator's soak — curl cannot
# exercise JS, the #26/#27 lesson.
PAGE="$(curl -s "http://127.0.0.1:$API/")"
echo "$PAGE" | grep -q 'id="filter"' \
  || { echo "FAIL: the header filter input is missing (issue #56)"; exit 1; }
echo "$PAGE" | grep -q "clear the filter to reorder" \
  || { echo "FAIL: the filter-blocked reorder honesty is missing (issue #56)"; exit 1; }
echo "$PAGE" | grep -q "max-height" && echo "$PAGE" | grep -q "position: sticky" \
  || { echo "FAIL: the section panes are missing (issue #55)"; exit 1; }
if echo "$PAGE" | grep -q "sbar"; then
  echo "FAIL: drawn-scrollbar remnants survived the native fallback (issue #55 round 3)"; exit 1
fi
echo "$PAGE" | grep -q "const matches = (p) => !filterText || base(p).toLowerCase().includes(filterText);" \
  || { echo "FAIL: the title-only matcher changed shape (issue #56 soak feedback)"; exit 1; }
echo "$PAGE" | grep -q "if (lastHistory) renderHistory(lastHistory);" \
  || { echo "FAIL: the filter would lag on the completions table (issue #56 soak feedback)"; exit 1; }
PAGE_COMPLETIONS="$(printf '%s\n' "$PAGE" | grep -n "Recent completions" | cut -d: -f1)"
PAGE_SKIPPED="$(printf '%s\n' "$PAGE" | grep -n "Skipped at startup" | cut -d: -f1)"
[ -n "$PAGE_COMPLETIONS" ] && [ -n "$PAGE_SKIPPED" ] && [ "$PAGE_COMPLETIONS" -lt "$PAGE_SKIPPED" ] \
  || { echo "FAIL: the completions table must come above the startup skips (issue #57)"; exit 1; }
frame | grep -q '"paused":false' \
  || { echo "FAIL: fresh frame not unpaused"; exit 1; }
# --max-time makes curl exit 28 after the window even on success, which
# pipefail would turn into a failure — capture first, assert on the
# captured text.
SSE_OUT="$(curl -s -N --max-time 2 "http://127.0.0.1:$API/api/progress")" || true
printf '%s\n' "$SSE_OUT" | grep -q '^data: ' \
  || { echo "FAIL: no SSE frame within 2s"; exit 1; }

echo "== pause: a dropped file waits =="
post /api/pause '{}' | grep -q '"status":"paused"' \
  || { echo "FAIL: pause command"; exit 1; }
frame | grep -q '"paused":true' || { echo "FAIL: pause not visible in frame"; exit 1; }
printf 'media-bytes-v1' > "$IN/movie.mkv"
# The poller-driven view shows a dropped file the moment it lands
# (awaiting), so the wait pins QUEUED — the thing this phase asserts.
wait_for 'frame | grep -q "movie.mkv" && frame | grep -q "\"queued\":1" && frame | grep -q "\"running\":\[\]" && echo yes || echo no' \
  "movie.mkv queued but not running while paused"

echo "== resume: the file encodes and publishes =="
post /api/resume '{}' | grep -q '"status":"resumed"' \
  || { echo "FAIL: resume command"; exit 1; }
wait_for '[ -e "$OUT/movie.m4v" ] && echo yes || echo no' "movie.m4v published"
COUNT1=$(invocations)

echo "== cancel: the running encode parks =="
printf 'media-b' > "$IN/other.mkv"
wait_for 'frame | grep -q "other.mkv" && frame | grep -q "\"progress\"" && echo yes || echo no' "other.mkv running"
SRC=$(frame | tr ',' '\n' | sed -n 's/.*"source_path":"\([^"]*other\.mkv\)".*/\1/p' | head -1)
[ -n "$SRC" ] || { echo "FAIL: could not read source path from frame"; exit 1; }
post /api/cancel "{\"source_path\":\"$SRC\"}" | grep -q '"status":"cancelled"' \
  || { echo "FAIL: cancel command"; exit 1; }
wait_for 'frame | grep -q "cancelled by operator" && echo yes || echo no' "the cancelled job to park"
[ -f "$OUT/other.m4v.failed" ] \
  || { echo "FAIL: no sidecar after cancel (parked state not durable)"; exit 1; }

echo "== re-arm: fresh budget, finishes =="
post /api/rearm "{\"source_path\":\"$SRC\"}" | grep -q '"status":"rearmed"' \
  || { echo "FAIL: rearm command"; exit 1; }
wait_for '[ -e "$OUT/other.m4v" ] && echo yes || echo no' "other.m4v published after re-arm"
[ -f "$OUT/other.m4v.failed" ] \
  && { echo "FAIL: sidecar survived re-arm + success"; exit 1; }

echo "== history: durations and average =="
curl -s "http://127.0.0.1:$API/api/history" | grep -q '"duration_ms":[0-9]' \
  || { echo "FAIL: no duration in history"; exit 1; }
curl -s "http://127.0.0.1:$API/api/history" | grep -q '"avg_duration_ms":[0-9]' \
  || { echo "FAIL: no average duration"; exit 1; }
# The encode's business logic rides the entry (issue #65, ADR 0017):
# the Selection's reasons and the exact invocation, served for the
# Details modal — and the page carries the modal surface itself.
curl -s "http://127.0.0.1:$API/api/history" | grep -q '"selection": *{' \
  || { echo "FAIL: no selection in the completion record"; exit 1; }
curl -s "http://127.0.0.1:$API/api/history" | grep -q '"cli_args": *\[' \
  || { echo "FAIL: no cli_args in the completion record"; exit 1; }
curl -s "http://127.0.0.1:$API/" | grep -q 'id="modal"' \
  || { echo "FAIL: the Details modal is missing from the page (issue #65)"; exit 1; }
curl -s "http://127.0.0.1:$API/" | grep -q 'data-cmd="details"' \
  || { echo "FAIL: the Details button is missing from the page (issue #65)"; exit 1; }
COUNT2=$(invocations)

echo "== source change mid-encode: visible as awaiting stability =="
printf 'mid-v1' > "$IN/mid.mkv"
wait_for 'frame | grep -q "mid.mkv" && frame | grep -q "\"progress\"" && echo yes || echo no' "mid.mkv running"
# A Sonarr-style quality upgrade overwriting the file mid-encode: the
# watcher stops the stale encode and promises a fresh one once the file
# re-stabilizes. That promise must be visible as awaiting stability —
# the soak found the file used to vanish from the dashboard for the
# whole window.
printf 'mid-v2-longer-higher-quality-rip' > "$IN/mid.mkv"
wait_for 'frame | grep -Eq "\"awaiting\":\[[^]]*mid\.mkv" && frame | grep -q "eligible_in_sec" && echo yes || echo no' "the changed source to show as awaiting stability with its countdown"
[ -f "$OUT/mid.m4v.failed" ] \
  && { echo "FAIL: source-change cancel wrote a sidecar (it is not a failure)"; exit 1; }
wait_for '[ -e "$OUT/mid.m4v" ] && echo yes || echo no' "mid.m4v re-encoded once stable"
COUNT3=$(invocations)

echo "== run 2: restart skips and counts =="
kill -TERM $WPID; wait $WPID 2>/dev/null || true
run_watcher "$TMP/run2.log"
wait_for 'frame | grep -q "\"skipped\":3" && echo yes || echo no' "startup scan to skip all three completed files"
# The startup scan must not park completed files in the section
# (issue #25): their own mtime already settled the window, so nothing
# awaits and nothing floods.
wait_for 'frame | grep -q "\"awaiting\":\[\]" && echo yes || echo no' "the awaiting section empty after the startup scan"
COUNT4=$(invocations)
[ "$COUNT4" = "$COUNT3" ] \
  || { echo "FAIL: restart re-encoded ($COUNT3 -> $COUNT4)"; exit 1; }

echo "== re-encode: a completed job encodes again =="
# Take the output_path from the history the way the dashboard does — the
# journal's own recorded key, never a hand-built path.
FINAL="$(curl -s "http://127.0.0.1:$API/api/history?limit=100" | tr ',' '\n' | sed -n 's/.*"output_path":"\([^"]*movie\.m4v\)".*/\1/p' | head -1)"
[ -n "$FINAL" ] || { echo "FAIL: movie.m4v missing from history"; exit 1; }
RESP="$(post /api/reencode "{\"output_path\":\"$FINAL\"}")"
echo "$RESP" | grep -q '"status":"queued"' \
  || { echo "FAIL: reencode command: $RESP"; echo "  (SMOKE_KEEP=1 preserves $TMP)"; exit 1; }
wait_for '[ "$(invocations)" -gt "$COUNT4" ] && echo yes || echo no' "the re-encode to run"
wait_for '[ -e "$OUT/movie.m4v" ] && [ "$(invocations)" -gt "$COUNT4" ] && echo yes || echo no' "movie.m4v republished"
COUNT5=$(invocations)

echo "== apostrophes: every path survives the round trip (issue #16) =="
# The paths travel through variables and JSON only; the wait_for
# conditions are single-quoted eval strings, so the apostrophe must
# never appear inside them.
printf 'media' > "$IN/don't stop.mkv"
DSOUT="$OUT/don't stop.m4v"
wait_for '[ -e "$DSOUT" ] && echo yes || echo no' "the apostrophe-named file to encode"
DS="$(curl -s "http://127.0.0.1:$API/api/history?limit=100" | tr ',' '\n' | sed -n "s/.*\"output_path\":\"\([^\"]*don't stop.m4v\)\".*/\1/p" | head -1)"
[ -n "$DS" ] || { echo "FAIL: apostrophe output missing from history"; echo "  (SMOKE_KEEP=1 preserves $TMP)"; exit 1; }
RESP="$(post /api/reencode "{\"output_path\":\"$DS\"}")"
echo "$RESP" | grep -q '"status":"queued"' \
  || { echo "FAIL: reencode of an apostrophe-named file: $RESP"; echo "  (SMOKE_KEEP=1 preserves $TMP)"; exit 1; }
wait_for '[ "$(grep -c "stop\.mkv" "$HBLOG")" -ge 2 ] && echo yes || echo no' "the re-encode to run"

echo "== re-encode while running: queues behind, no refusal (#22) =="
# Re-encode movie; while THAT encode is in flight, re-encode movie
# again — the second command must queue a fresh cycle behind the
# running one, not answer 409.
RE1="$(post /api/reencode "{\"output_path\":\"$FINAL\"}")"
echo "$RE1" | grep -q '"status":"queued"' \
  || { echo "FAIL: first re-encode of the phase: $RE1"; exit 1; }
# Pin MOVIE ITSELF in the running array: the previous phase's encode is
# still in flight when this phase starts (its wait passes at encode
# start), and that lingering progress must not satisfy this wait —
# otherwise the second POST lands on a still-pending entry and no
# behind-cycle exists.
wait_for 'frame | grep -Eq "\"running\":\[[^]]*movie\.mkv" && echo yes || echo no' "movie itself encoding again"
RE2="$(post /api/reencode "{\"output_path\":\"$FINAL\"}")"
echo "$RE2" | grep -q '"status":"queued"' \
  || { echo "FAIL: re-encode while running: $RE2"; echo "  (SMOKE_KEEP=1 preserves $TMP)"; exit 1; }
COUNT_RE0=$(invocations)
# COUNT_RE0 already includes the in-flight encode's invocation; only
# the queued-behind cycle is still owed.
wait_for '[ "$(invocations)" -ge $((COUNT_RE0 + 1)) ] && echo yes || echo no' "the queued-behind cycle to finish"

echo "== hold: a queued job waits out encodes and upgrades =="
post /api/pause '{}' > /dev/null
printf 'h-a' > "$IN/h-a.mkv"; printf 'h-b' > "$IN/h-b.mkv"; printf 'h-c' > "$IN/h-c.mkv"
wait_for 'frame | grep -q "\"queued\":3" && echo yes || echo no' "three files queued while paused"
HOLD="$(frame | tr ',' '\n' | sed -n 's/.*"source_path":"\([^"]*h-b\.mkv\)".*/\1/p' | head -1)"
[ -n "$HOLD" ] || { echo "FAIL: could not read h-b path from frame"; exit 1; }
post /api/hold "{\"source_path\":\"$HOLD\"}" | grep -q '"status":"held"' \
  || { echo "FAIL: hold command"; exit 1; }
wait_for 'frame | grep -q "held by operator" && echo yes || echo no' "the held job to park"
post /api/resume '{}' > /dev/null
wait_for '[ -e "$OUT/h-a.m4v" ] && [ -e "$OUT/h-c.m4v" ] && echo yes || echo no' "the unheld files to encode"
[ -e "$OUT/h-b.m4v" ] && { echo "FAIL: the held file encoded"; exit 1; }

# A Sonarr-style upgrade of the held source must not release it
# (ADR 0004: hold blocks re-arm; only Re-arm runs it).
printf 'h-b-upgrade-much-longer-higher-quality-rip' > "$IN/h-b.mkv"
sleep 4  # re-stabilize + a scan cycle: long enough to prove the hold held
[ -e "$OUT/h-b.m4v" ] && { echo "FAIL: a source upgrade released the hold"; exit 1; }
frame | grep -q "held by operator" || { echo "FAIL: hold vanished from the parked list after the upgrade"; exit 1; }
post /api/rearm "{\"source_path\":\"$HOLD\"}" | grep -q '"status":"rearmed"' \
  || { echo "FAIL: rearm after hold"; exit 1; }
wait_for '[ -e "$OUT/h-b.m4v" ] && echo yes || echo no' "the released file to encode"

echo "== order: FIFO base, manual reorder honored by the workers =="
post /api/pause '{}' > /dev/null
# Drop the files one at a time, waiting for each to enqueue, so the
# queue's FIFO order is KNOWN: discovery order is map-random in the
# poller, and the smoke must never assume it (the same lesson as the
# journal-key one — pin deterministic things only).
printf 'o-a' > "$IN/o-a.mkv"
wait_for 'frame | grep -q "\"queued\":1" && echo yes || echo no' "o-a queued while paused"
printf 'o-b' > "$IN/o-b.mkv"
wait_for 'frame | grep -q "\"queued\":2" && echo yes || echo no' "o-b queued behind o-a"
printf 'o-c' > "$IN/o-c.mkv"
wait_for 'frame | grep -q "\"queued\":3" && echo yes || echo no' "o-c queued behind o-b"
OC="$(frame | tr ',' '\n' | sed -n 's/.*"source_path":"\([^"]*o-c\.mkv\)".*/\1/p' | head -1)"
[ -n "$OC" ] || { echo "FAIL: could not read o-c path from frame"; echo "  (SMOKE_KEEP=1 preserves $TMP)"; exit 1; }
RESP="$(post /api/reorder "{\"source_path\":\"$OC\",\"direction\":\"up\"}")"
echo "$RESP" | grep -q '"status":"moved"' \
  || { echo "FAIL: first reorder up: $RESP"; echo "  (SMOKE_KEEP=1 preserves $TMP)"; exit 1; }
RESP="$(post /api/reorder "{\"source_path\":\"$OC\",\"direction\":\"up\"}")"
echo "$RESP" | grep -q '"status":"moved"' \
  || { echo "FAIL: second reorder up: $RESP"; echo "  (SMOKE_KEEP=1 preserves $TMP)"; exit 1; }
post /api/resume '{}' > /dev/null
wait_for '[ -e "$OUT/o-a.m4v" ] && [ -e "$OUT/o-b.m4v" ] && [ -e "$OUT/o-c.m4v" ] && echo yes || echo no' "all three to encode"
LINE_C=$(grep -n 'o-c\.mkv' "$HBLOG" | head -1 | cut -d: -f1)
LINE_A=$(grep -n 'o-a\.mkv' "$HBLOG" | head -1 | cut -d: -f1)
LINE_B=$(grep -n 'o-b\.mkv' "$HBLOG" | head -1 | cut -d: -f1)
[ -n "$LINE_C" ] && [ -n "$LINE_A" ] && [ -n "$LINE_B" ] \
  || { echo "FAIL: the fake's run log does not name its inputs"; exit 1; }
[ "$LINE_C" -lt "$LINE_A" ] && [ "$LINE_A" -lt "$LINE_B" ] \
  || { echo "FAIL: encode order was o-c@$LINE_C o-a@$LINE_A o-b@$LINE_B — the reorder was ignored"; exit 1; }

echo "== forget: a held cycle leaves, and stays gone (#28) =="
# The operator's exact flow: re-encode by command, hold it, then
# decide the existing output stands. Forget drops the cycle; no
# invocation, no sidecar, nothing queued or parked.
post /api/pause '{}' > /dev/null
RE="$(post /api/reencode "{\"output_path\":\"$FINAL\"}")"
echo "$RE" | grep -q '"status":"queued"' \
  || { echo "FAIL: re-encode for the forget phase: $RE"; exit 1; }
wait_for 'frame | grep -q "\"queued\":1" && echo yes || echo no' "the re-encoded cycle queued while paused"
FSRC="$(frame | tr ',' '\n' | sed -n 's/.*"source_path":"\([^"]*movie\.mkv\)".*/\1/p' | head -1)"
[ -n "$FSRC" ] || { echo "FAIL: could not read the movie path from the frame"; exit 1; }
post /api/hold "{\"source_path\":\"$FSRC\"}" > /dev/null
wait_for 'frame | grep -q "held by operator" && echo yes || echo no' "the cycle held"
COUNT_F0=$(invocations)
RESP="$(post /api/forget "{\"source_path\":\"$FSRC\"}")"
echo "$RESP" | grep -q '"status":"forgotten"' \
  || { echo "FAIL: forget: $RESP"; echo "  (SMOKE_KEEP=1 preserves $TMP)"; exit 1; }
wait_for 'frame | grep -q "\"parked\":0" && frame | grep -q "\"queued\":0" && echo yes || echo no' "the forgotten cycle gone from parked and queued"
[ -f "$OUT/movie.m4v.failed" ] && { echo "FAIL: forget left the held sidecar"; exit 1; }
sleep 2
[ "$(invocations)" = "$COUNT_F0" ] \
  || { echo "FAIL: the forgotten cycle encoded anyway"; exit 1; }
post /api/resume '{}' > /dev/null

echo "== run 3: a held job restores parked across a restart =="
post /api/pause '{}' > /dev/null
printf 'hold-r' > "$IN/hold-r.mkv"
wait_for 'frame | grep -q "hold-r.mkv" && frame | grep -q "\"queued\":1" && echo yes || echo no' "hold-r queued while paused"
HR="$(frame | tr ',' '\n' | sed -n 's/.*"source_path":"\([^"]*hold-r\.mkv\)".*/\1/p' | head -1)"
[ -n "$HR" ] || { echo "FAIL: could not read hold-r path from frame"; exit 1; }
post /api/hold "{\"source_path\":\"$HR\"}" | grep -q '"status":"held"' \
  || { echo "FAIL: hold before restart"; exit 1; }
kill -TERM $WPID; wait $WPID 2>/dev/null || true
run_watcher "$TMP/run3.log"
wait_for 'frame | grep -q "held by operator" && frame | grep -q "hold-r.mkv" && echo yes || echo no' "the held job to restore as parked"
[ -e "$OUT/hold-r.m4v" ] && { echo "FAIL: held job encoded across a restart"; exit 1; }
COUNTR=$(invocations)
sleep 3  # a scan cycle passes; the hold must keep holding
[ "$(invocations)" = "$COUNTR" ] \
  || { echo "FAIL: the held job started encoding after the restart"; exit 1; }
post /api/rearm "{\"source_path\":\"$HR\"}" | grep -q '"status":"rearmed"' \
  || { echo "FAIL: rearm the held job"; exit 1; }
wait_for '[ -e "$OUT/hold-r.m4v" ] && echo yes || echo no' "the released job to encode"
kill -TERM $WPID; wait $WPID 2>/dev/null || true

J="$OUT/.history.jsonl"
ENTRIES=$(wc -l < "$J" | tr -d ' ')
[ "$ENTRIES" -eq 15 ] || { echo "FAIL: journal has $ENTRIES entries, want 15 (movie ×4, other, mid, don't stop ×2, h-a, h-b, h-c, o-a, o-b, o-c, hold-r)"; exit 1; }

echo "SMOKE OK: encode=$COUNT1 after-cancel=$COUNT2 rearm-visible=$COUNT3 restart-skip=$COUNT4 reencode=$COUNT5 hold-and-reorder=run2 held-restart=run3 journal=$ENTRIES"
