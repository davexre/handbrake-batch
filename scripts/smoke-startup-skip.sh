#!/bin/bash
# Process-level smoke for the startup-skip census (ADR 0009, issue #38).
# Real watcher builds, fake HandBrakeCLI/ffprobe, fresh phases:
#
#   phase 1  census          pre-existing files + SKIP_EXISTING_ON_START
#                            -> durably skipped, zero encodes, marker written
#   phase 2  restart         marker present: no re-census, still zero encodes
#   phase 3  new arrival     a file that appears after startup encodes
#   phase 4  Re-arm          the dashboard command releases one census skip
#   phase 5  source change   a changed source re-arms out of the skip
#
# Usage: scripts/smoke-startup-skip.sh   (from anywhere in the repo)
#        SMOKE_API_PORT=18081 can override the API port.
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
BASE="${TMPDIR:-/tmp}"; BASE="${BASE%/}"
TMP="$(mktemp -d "$BASE/wt-smoke-skip.XXXXXX")"
IN="$TMP/input"; OUT="$TMP/output"; CFG="$TMP/config"
API="${SMOKE_API_PORT:-18081}"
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

# fake HandBrakeCLI: counts invocations, writes the -o output, succeeds.
cat > "$TMP/handbrake.sh" <<'EOF'
#!/bin/sh
out=""; prev=""
for a in "$@"; do
  if [ "$prev" = "-o" ]; then out="$a"; fi
  prev="$a"
done
echo run >> "$HBLOG"
printf '%s\r' 'Encoding: task 1 of 1, 99.9 % (x fps)'
echo 'libhb: work result = 0'
[ -n "$out" ] && : > "$out"
exit 0
EOF
chmod +x "$TMP/handbrake.sh"

# Orchestrator-level env (ADR 0013): the port and the config locator
# stay env — every behavioral knob (including the census option)
# moves into config.json below, because the smokes model the
# canonical deployment. HBLOG is fake-binary plumbing, not a watcher
# knob.
export HBLOG="$TMP/hb.log"; : > "$HBLOG"
export API_PORT="$API"
export CONFIG_DIR="$CFG"

# The startup gate (ADR 0008) requires a loadable preset.
cp "$REPO/default-preset.json" "$CFG/preset.json"

# The watcher's knobs, config.json-shaped (ADR 0013).
cat > "$CFG/config.json" <<EOF
{
  "PRESET_FILE": "$CFG/preset.json",
  "HAND_BRAKE": "$TMP/handbrake.sh",
  "FFPROBE": "$TMP/ffprobe.sh",
  "STABILITY_SECONDS": 1,
  "POLL_INTERVAL": "300ms",
  "MAX_ATTEMPTS": 2,
  "SKIP_EXISTING_ON_START": 1
}
EOF

run_watcher() {  # run_watcher <logfile>
  "$TMP/watcher" -input-dir "$IN" -output-dir "$OUT" >> "$1" 2>&1 &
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

echo "== build =="
(cd "$REPO/watcher" && go build -o "$TMP/watcher" ./cmd/watcher)

echo "== phase 1: census marks the pre-existing tree =="
printf 'old-library-a' > "$IN/census_a.mkv"
# Nested, like a real library: its sidecar lands in a mirrored output
# subdirectory that a fresh tree does not have — the blind spot that
# survived every gate until the first real soak (ADR 0009).
mkdir -p "$IN/Show/Season 01"
printf 'old-library-b' > "$IN/Show/Season 01/census_b.mkv"
run_watcher "$TMP/run1.log"
wait_for 'curl -s -o /dev/null -w "%{http_code}" "http://127.0.0.1:$API/api/queue" | grep -q 200 && echo yes || echo no' "API to serve /api/queue"
# ADR 0013's pin: the smoke models the canonical config.json
# deployment — zero deprecation warnings in the log.
[ -z "$(grep "deprecation:" "$TMP/run1.log" || true)" ] \
  || { echo "FAIL: the smoke set a deprecated env knob:"; grep "deprecation:" "$TMP/run1.log"; exit 1; }
wait_for '[ -e "$OUT/.startup-skip.done" ] && echo yes || echo no' "census marker"
[ "$(invocations)" = "0" ] || { echo "FAIL: census encoded something (invocations=$(invocations))"; exit 1; }
grep -q '"startup_skipped": *true' "$OUT/census_a.m4v.failed" \
  || { echo "FAIL: no startup-skip sidecar for census_a"; cat "$OUT/census_a.m4v.failed" 2>/dev/null; exit 1; }
grep -q '"startup_skipped": *true' "$OUT/Show/Season 01/census_b.m4v.failed" \
  || { echo "FAIL: no startup-skip sidecar for the nested census_b"; cat "$OUT/Show/Season 01/census_b.m4v.failed" 2>/dev/null; exit 1; }
frame | grep -q '"startup_skipped":2' \
  || { echo "FAIL: blue list count"; frame; exit 1; }
frame | grep -q '"skipped":0' \
  || { echo "FAIL: the census must not touch the oracle's skip counter"; frame; exit 1; }
echo "phase1: two files durably skipped, zero encodes, marker written"

echo "== phase 2: restart restores the skips, no re-census =="
kill -TERM $WPID; wait $WPID 2>/dev/null || true
run_watcher "$TMP/run2.log"
wait_for 'curl -s -o /dev/null -w "%{http_code}" "http://127.0.0.1:$API/api/queue" | grep -q 200 && echo yes || echo no' "API back up"
sleep 2
[ "$(invocations)" = "0" ] || { echo "FAIL: restart encoded something (invocations=$(invocations))"; exit 1; }
frame | grep -q '"startup_skipped":2' || { echo "FAIL: blue list after restart"; frame; exit 1; }
grep -q "restored startup skip (Re-arm or change the source to encode it)" "$TMP/run2.log" \
  || { echo "FAIL: the restore must say what happened, like every sibling restore"; exit 1; }
echo "phase2: restart kept both skips, zero encodes"

echo "== phase 3: a file that arrives after startup encodes =="
printf 'fresh-arrival' > "$IN/fresh.mkv"
wait_for '[ "$(invocations)" -ge 1 ] && echo yes || echo no' "fresh file to encode"
frame | grep -q '"startup_skipped":2' || { echo "FAIL: fresh arrival disturbed the census list"; frame; exit 1; }
COUNT3=$(invocations)
echo "phase3: fresh file encoded (invocations=$COUNT3)"

echo "== phase 4: Re-arm releases one census skip =="
curl -s -X POST -H 'Content-Type: application/json' \
  -d "{\"source_path\":\"$IN/census_a.mkv\"}" "http://127.0.0.1:$API/api/rearm" | grep -q '"status":"rearmed"' \
  || { echo "FAIL: re-arm refused the census skip"; exit 1; }
wait_for '[ "$(invocations)" -ge 2 ] && echo yes || echo no' "re-armed census file to encode"
[ -e "$OUT/census_a.m4v.failed" ] && { echo "FAIL: re-arm left the sidecar behind"; exit 1; }
frame | grep -q '"startup_skipped":1' || { echo "FAIL: blue list after re-arm"; frame; exit 1; }
echo "phase4: re-arm encoded the file, cleared its sidecar (invocations=$(invocations))"

echo "== phase 5: a source change re-arms the last skip =="
printf 'old-library-b-upgraded' > "$IN/Show/Season 01/census_b.mkv"
touch "$IN/Show/Season 01/census_b.mkv"
wait_for '[ "$(invocations)" -ge 3 ] && echo yes || echo no' "changed census source to re-arm"
wait_for 'frame | grep -q "\"startup_skipped\":0" && echo yes || echo no' "blue list to empty"
[ -e "$OUT/Show/Season 01/census_b.m4v.failed" ] && { echo "FAIL: re-arm left the sidecar behind"; exit 1; }
kill -TERM $WPID; wait $WPID 2>/dev/null || true
echo "phase5: source change re-armed and encoded (invocations=$(invocations))"

echo "SMOKE OK: census=2 restart=0 fresh=1 rearm=1 change=1 blue-list=drained-to-0"
