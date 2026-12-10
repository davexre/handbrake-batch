#!/bin/bash
# Process-level smoke for the work root (ADR 0011, issue #41).
# Real watcher builds, fake HandBrakeCLI/ffprobe, fresh phases:
#
#   phase 1  legacy          no WORK_DIR: state accrues in the output
#                            tree — a startup-skip mark + sidecar, a
#                            failure sidecar, the journal, the marker,
#                            the heartbeat
#   phase 2  adoption        restart with -work-dir: startup migrates
#                            every legacy state file, the journal skip
#                            holds at its new home, the held-class
#                            records restore from the work root, and
#                            the output tree keeps only outputs
#   phase 3  new failures    a re-armed job's fresh sidecar lands at
#                            the WORK location, never next to the
#                            output
#   phase 4  restart         everything holds under the work root
#
# Usage: scripts/smoke-work-root.sh   (from anywhere in the repo)
#        SMOKE_API_PORT=18084 can override the API port.
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
BASE="${TMPDIR:-/tmp}"; BASE="${BASE%/}"
TMP="$(mktemp -d "$BASE/wt-smoke-work.XXXXXX")"
IN="$TMP/input"; OUT="$TMP/output"; WORK="$TMP/work"; CFG="$TMP/config"
API="${SMOKE_API_PORT:-18084}"
mkdir -p "$IN" "$OUT" "$WORK" "$CFG"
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

# fake HandBrakeCLI: counts invocations, writes the -o output,
# succeeds — except for jobs whose output path says "broken", which
# fail like a real encode error (exit 3, never the exit-1 skip).
cat > "$TMP/handbrake.sh" <<'EOF'
#!/bin/sh
out=""; prev=""
for a in "$@"; do
  if [ "$prev" = "-o" ]; then out="$a"; fi
  prev="$a"
done
echo run >> "$HBLOG"
printf '%s\r' 'Encoding: task 1 of 1, 99.9 % (x fps)'
case "$out" in
  *broken*)
    echo 'ERROR: could not read the source'
    exit 3
    ;;
esac
echo 'libhb: work result = 0'
[ -n "$out" ] && : > "$out"
exit 0
EOF
chmod +x "$TMP/handbrake.sh"

# Orchestrator-level env (ADR 0013): the port and the config locator
# stay env. The behavioral knobs — including the fake binaries and
# the census option — live in config.json below, because the smokes
# model the canonical deployment. HBLOG is fake-binary plumbing, not
# a watcher knob.
export HBLOG="$TMP/hb.log"; : > "$HBLOG"
export API_PORT="$API"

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
  "MAX_ATTEMPTS": 1,
  "SKIP_EXISTING_ON_START": 1
}
EOF

run_watcher() {  # run_watcher <logfile> [work-dir]
  if [ "$#" -gt 1 ]; then
    "$TMP/watcher" -config-dir "$CFG" -input-dir "$IN" -output-dir "$OUT" -work-dir "$2" >> "$1" 2>&1 &
  else
    "$TMP/watcher" -config-dir "$CFG" -input-dir "$IN" -output-dir "$OUT" >> "$1" 2>&1 &
  fi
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

echo "== phase 1: legacy deployment accrues state in the output tree =="
printf 'old-library' > "$IN/old.mkv"
run_watcher "$TMP/run1.log"
wait_for 'curl -s -o /dev/null -w "%{http_code}" "http://127.0.0.1:$API/api/queue" | grep -q 200 && echo yes || echo no' "API to serve /api/queue"
# ADR 0013's pin: the smoke models the canonical config.json
# deployment — zero deprecation warnings in the log.
[ -z "$(grep "deprecation:" "$TMP/run1.log" || true)" ] \
  || { echo "FAIL: the smoke set a deprecated env knob:"; grep "deprecation:" "$TMP/run1.log"; exit 1; }
wait_for '[ -e "$OUT/.startup-skip.done" ] && echo yes || echo no' "census marker at the output root"
wait_for '[ -e "$OUT/old.mkv" ] 2>/dev/null; [ -e "$OUT/old.m4v.failed" ] && echo yes || echo no' "startup-skip sidecar next to the output"
# Post-census arrivals: one encodes, one fails and parks (MAX_ATTEMPTS=1).
printf 'fine-media' > "$IN/ok.mkv"
printf 'doomed-media' > "$IN/broken.mkv"
wait_for '[ "$(invocations)" -ge 2 ] && echo yes || echo no' "both arrivals to run"
wait_for '[ -e "$OUT/ok.m4v" ] && echo yes || echo no' "the good file to publish"
wait_for '[ -e "$OUT/broken.m4v.failed" ] && echo yes || echo no' "the failure sidecar next to the output"
wait_for '[ -e "$OUT/.heartbeat" ] && echo yes || echo no' "heartbeat at the output root"
[ -e "$OUT/.history.jsonl" ] || { echo "FAIL: no legacy journal at the output root"; exit 1; }
COUNT1=$(invocations)
[ "$COUNT1" = "2" ] || { echo "FAIL: invocations=$COUNT1, want 2"; exit 1; }
# A killed-encode stand-in: a nested partial the watcher never got to
# publish or remove. Real libraries leave this shape behind (a
# container killed mid-encode), and the first draft of this smoke
# never created it — both its jobs' partials were consumed, so the
# adoption removed a flat empty dir and the empty-skeleton case
# never fired (the soak caught what the smoke could not see).
mkdir -p "$OUT/.processing/Show"
printf 'killed-mid-encode' > "$OUT/.processing/Show/S01E01.m4v"
echo "phase1: 1 startup-skip + 1 failure sidecar + journal + marker + heartbeat in the output tree, plus a killed-encode partial (invocations=$COUNT1)"

echo "== phase 2: WORK_DIR activates — startup adopts the legacy state =="
kill -TERM $WPID; wait $WPID 2>/dev/null || true
run_watcher "$TMP/run2.log" "$WORK"
wait_for 'curl -s -o /dev/null -w "%{http_code}" "http://127.0.0.1:$API/api/queue" | grep -q 200 && echo yes || echo no' "API back up"
grep -q "work root adopted" "$TMP/run2.log" \
  || { echo "FAIL: the adoption must announce itself"; cat "$TMP/run2.log"; exit 1; }
grep -q "2 sidecar(s), 2 state file(s)" "$TMP/run2.log" \
  || { echo "FAIL: the adoption must report what moved"; grep "work root" "$TMP/run2.log"; exit 1; }
grep -q "removed 1 stale heartbeat" "$TMP/run2.log" \
  || { echo "FAIL: the stale heartbeat must be removed from the output tree"; grep "work root" "$TMP/run2.log"; exit 1; }
# Every legacy state file moved: the output tree keeps only outputs.
for f in .history.jsonl .heartbeat .startup-skip.done old.m4v.failed broken.m4v.failed; do
  [ -e "$OUT/$f" ] && { echo "FAIL: $f survived in the output tree"; exit 1; }
done
[ -e "$OUT/.processing" ] && { echo "FAIL: the legacy staging tree survived"; exit 1; }
[ -e "$WORK/.processing/Show/S01E01.m4v" ] || { echo "FAIL: the killed-encode partial did not move tree-shaped"; exit 1; }
for f in .history.jsonl .startup-skip.done old.m4v.failed broken.m4v.failed; do
  [ -e "$WORK/$f" ] || { echo "FAIL: $f missing from the work root"; ls -la "$WORK"; exit 1; }
done
wait_for '[ -e "$WORK/.heartbeat" ] && echo yes || echo no' "heartbeat at the work root"
# The durable semantics hold from the work root: the startup skip
# restores, the journal skip keeps the completed file encoded-once,
# the failure parks — and nothing re-encodes.
wait_for 'grep -q "restored startup skip" "$TMP/run2.log" && echo yes || echo no' "the startup skip to restore from the work root"
wait_for '[ "$(grep -c "skip: output exists" "$TMP/run2.log" || true)" -ge 1 ] && echo yes || echo no' "journal skip at the work root"
wait_for 'grep -q "restored parked job" "$TMP/run2.log" && echo yes || echo no' "the failure budget to restore parked"
sleep 2
[ "$(invocations)" = "2" ] || { echo "FAIL: adoption re-encoded something (invocations=$(invocations))"; exit 1; }
echo "phase2: 2 sidecars + journal + marker migrated; skips and restores all hold from the work root"

echo "== phase 3: a re-armed failure writes its fresh sidecar at the work root =="
curl -s -X POST -H 'Content-Type: application/json' \
  -d "{\"source_path\":\"$IN/broken.mkv\"}" "http://127.0.0.1:$API/api/rearm" | grep -q '"status":"rearmed"' \
  || { echo "FAIL: re-arm refused the parked job"; exit 1; }
wait_for '[ "$(invocations)" -ge 3 ] && echo yes || echo no' "the re-armed failure to run and park again"
wait_for '[ -e "$WORK/broken.m4v.failed" ] && echo yes || echo no' "the fresh sidecar at the work root"
sleep 1
[ -e "$OUT/broken.m4v.failed" ] && { echo "FAIL: the fresh sidecar landed next to the output"; exit 1; }
echo "phase3: re-arm re-failed at the work root, output tree stayed clean (invocations=$(invocations))"

echo "== phase 4: restart under the work root — everything holds =="
kill -TERM $WPID; wait $WPID 2>/dev/null || true
run_watcher "$TMP/run3.log" "$WORK"
wait_for 'curl -s -o /dev/null -w "%{http_code}" "http://127.0.0.1:$API/api/queue" | grep -q 200 && echo yes || echo no' "API back up"
wait_for '[ "$(grep -c "skip: output exists" "$TMP/run3.log" || true)" -ge 1 ] && echo yes || echo no' "journal skip after restart"
wait_for 'grep -q "restored startup skip" "$TMP/run3.log" && echo yes || echo no' "startup skip after restart"
wait_for 'grep -q "restored parked job" "$TMP/run3.log" && echo yes || echo no' "parked job after restart"
sleep 2
[ "$(invocations)" = "3" ] || { echo "FAIL: restart re-encoded something (invocations=$(invocations))"; exit 1; }
kill -TERM $WPID; wait $WPID 2>/dev/null || true
echo "phase4: restart held every durable state at the work root, zero encodes"

echo "SMOKE OK: legacy=accrued adoption=3-sidecars+journal+marker new-failures=work-located restart=0-encodes"
