#!/bin/bash
# Process-level smoke for the output mapping (ADR 0010, issue #40).
# Real watcher builds, fake HandBrakeCLI/ffprobe, fresh phases:
#
#   phase 1  mapped encodes   OUTPUT_MAPPINGS rewrites input/movies ->
#                            output/Film Library and input/tv ->
#                            output/TV Shows; an unmatched path mirrors;
#                            the startup log lists the active rules
#   phase 2  restart         the journal skip holds at the MAPPED finals
#                            — zero re-encodes
#   phase 3  broken rules    a rule that won't compile refuses startup,
#                            naming the rule (the preset-gate precedent)
#
# Usage: scripts/smoke-output-mapping.sh   (from anywhere in the repo)
#        SMOKE_API_PORT=18083 can override the API port.
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
BASE="${TMPDIR:-/tmp}"; BASE="${BASE%/}"
TMP="$(mktemp -d "$BASE/wt-smoke-map.XXXXXX")"
IN="$TMP/input"; OUT="$TMP/output"; CFG="$TMP/config"; CFG2="$TMP/config-broken"
API="${SMOKE_API_PORT:-18083}"
mkdir -p "$IN" "$OUT" "$CFG" "$CFG2"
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
# stay env. The behavioral knobs — including the fake binaries and
# the mapping rules — all live in config.json below, because the
# smokes model the canonical deployment. HBLOG is fake-binary
# plumbing, not a watcher knob.
export HBLOG="$TMP/hb.log"; : > "$HBLOG"
export API_PORT="$API"

# The startup gate (ADR 0008) requires a loadable preset.
cp "$REPO/default-preset.json" "$CFG/preset.json"

# The watcher's knobs + the operator's issue #40 example, one rule
# per line — with replacements that differ from the input segments
# by more than case, so the mirror-absence checks stay honest on
# case-insensitive filesystems (macOS dev boxes; the case-only
# variant fakes a bypass).
cat > "$CFG/config.json" <<EOF
{
  "PRESET_FILE": "$CFG/preset.json",
  "HAND_BRAKE": "$TMP/handbrake.sh",
  "FFPROBE": "$TMP/ffprobe.sh",
  "STABILITY_SECONDS": 1,
  "POLL_INTERVAL": "300ms",
  "MAX_ATTEMPTS": 2,
  "OUTPUT_MAPPINGS": [
    {"match": "^movies/", "replace": "Film Library/{{alpha}}/"},
    {"match": "^tv/", "replace": "TV Shows/"}
  ]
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

echo "== build =="
(cd "$REPO/watcher" && go build -o "$TMP/watcher" ./cmd/watcher)

echo "== phase 1: mapped encodes land in the rewritten tree =="
mkdir -p "$IN/movies" "$IN/tv/Show" "$IN/misc"
printf 'a-movie' > "$IN/movies/Night.mkv"
printf 'a-show' > "$IN/tv/Show/S01E01.mkv"
printf 'a-clip' > "$IN/misc/Clip.mkv"
run_watcher "$TMP/run1.log"
wait_for 'curl -s -o /dev/null -w "%{http_code}" "http://127.0.0.1:$API/api/queue" | grep -q 200 && echo yes || echo no' "API to serve /api/queue"
# ADR 0013's pin: the smoke models the canonical config.json
# deployment — zero deprecation warnings in the log.
[ -z "$(grep "deprecation:" "$TMP/run1.log" || true)" ] \
  || { echo "FAIL: the smoke set a deprecated env knob:"; grep "deprecation:" "$TMP/run1.log"; exit 1; }
wait_for '[ "$(invocations)" -ge 3 ] && echo yes || echo no' "all three files to encode"
grep -q "output mapping active" "$TMP/run1.log" \
  || { echo "FAIL: the startup log must announce the mapping"; exit 1; }
grep -q 'OUTPUT_MAPPINGS: \^movies/ -> Film Library/' "$TMP/run1.log" \
  || { echo "FAIL: the startup log must list the rules"; exit 1; }
# The {{alpha}} token (issue #70, ADR 0019): Night buckets under N.
[ -e "$OUT/Film Library/N/Night.m4v" ] || { echo "FAIL: movies/ did not land in the N bucket"; exit 1; }
[ -e "$OUT/Film Library/Night.m4v" ] && { echo "FAIL: the output escaped its bucket"; exit 1; }
[ -e "$OUT/TV Shows/Show/S01E01.m4v" ] || { echo "FAIL: tv/ did not land in TV Shows/"; exit 1; }
[ -e "$OUT/misc/Clip.m4v" ] || { echo "FAIL: the unmatched path must mirror"; exit 1; }
[ -e "$OUT/movies/Night.m4v" ] && { echo "FAIL: the output also landed at the unmapped mirror"; exit 1; }
[ -e "$OUT/tv/Show/S01E01.m4v" ] && { echo "FAIL: the output also landed at the unmapped mirror"; exit 1; }
COUNT1=$(invocations)
[ "$COUNT1" = "3" ] || { echo "FAIL: invocations=$COUNT1, want exactly 3"; exit 1; }
echo "phase1: 2 mapped + 1 mirrored output, rules logged (invocations=$COUNT1)"

echo "== phase 2: restart — the skip oracle holds at the mapped finals =="
kill -TERM $WPID; wait $WPID 2>/dev/null || true
run_watcher "$TMP/run2.log"
wait_for 'curl -s -o /dev/null -w "%{http_code}" "http://127.0.0.1:$API/api/queue" | grep -q 200 && echo yes || echo no' "API back up"
wait_for '[ "$(grep -c "skip: output exists" "$TMP/run2.log" || true)" -ge 3 ] && echo yes || echo no' "all three files to skip at their mapped finals"
[ "$(invocations)" = "3" ] || { echo "FAIL: restart re-encoded something (invocations=$(invocations))"; exit 1; }
frame | grep -q '"skipped":3' \
  || { echo "FAIL: the restart recount must show 3 skips"; frame; exit 1; }
echo "phase2: restart skipped all three at the mapped finals, zero encodes"

echo "== phase 3: a rule that won't compile refuses to start =="
kill -TERM $WPID; wait $WPID 2>/dev/null || true
cp "$REPO/default-preset.json" "$CFG2/preset.json"
# CFG2's config.json carries the same knob shape plus the broken
# rule — the refusal must come from the mapping gate, not from some
# other misconfiguration.
cat > "$CFG2/config.json" <<EOF
{
  "PRESET_FILE": "$CFG2/preset.json",
  "HAND_BRAKE": "$TMP/handbrake.sh",
  "FFPROBE": "$TMP/ffprobe.sh",
  "STABILITY_SECONDS": 1,
  "POLL_INTERVAL": "300ms",
  "MAX_ATTEMPTS": 2,
  "OUTPUT_MAPPINGS": [
    {"match": "^(tv", "replace": "TV Shows/"}
  ]
}
EOF
"$TMP/watcher" -config-dir "$CFG2" -input-dir "$IN" -output-dir "$OUT" > "$TMP/run3.log" 2>&1 \
  && { echo "FAIL: broken rules must refuse to start"; exit 1; } || RC=$?
[ "${RC:-0}" -ne 0 ] || { echo "FAIL: the watcher exited 0 on broken rules"; exit 1; }
grep -q "OUTPUT_MAPPINGS is not usable: rule 1" "$TMP/run3.log" \
  || { echo "FAIL: the fatal must name rule 1"; cat "$TMP/run3.log"; exit 1; }
grep -q "does not compile" "$TMP/run3.log" \
  || { echo "FAIL: the fatal must say why"; cat "$TMP/run3.log"; exit 1; }
[ "$(invocations)" = "3" ] || { echo "FAIL: the refusal burned an attempt (invocations=$(invocations))"; exit 1; }
echo "phase3: broken rule refused startup, named rule 1, zero encodes"

echo "SMOKE OK: mapped=2 mirrored=1 restart-skips=3 broken-rule-refusal=1"
