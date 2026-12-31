#!/bin/bash
# Process-level smoke test for the durable-state behavior (ADR 0002).
# Drives the real watcher binary against fake HandBrakeCLI/ffprobe:
#
#   run 1: encode movie.mkv -> publish + journal entry
#   run 2: same trees, fresh process -> must SKIP (journal oracle)
#   run 3: source upgraded in place -> must RE-ENCODE (fingerprint
#          mismatch; the "upgrade landed while the watcher was down"
#          case)
#   run 4: restart against the new fingerprint -> must SKIP again
#
# Usage: scripts/smoke-durable-state.sh   (from anywhere in the repo)
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/wt-smoke.XXXXXX")"
IN="$TMP/input"; OUT="$TMP/output"; CFG="$TMP/config"
mkdir -p "$IN" "$OUT" "$CFG"
trap 'kill -TERM ${WPID:-0} 2>/dev/null || true; rm -rf "$TMP"' EXIT

FIXTURE="$(ls "$REPO"/watcher/internal/selection/testdata/case_01_*.json | head -1)"

# fake ffprobe: prints the fixture regardless of input.
cat > "$TMP/ffprobe.sh" <<EOF
#!/bin/sh
cat "$FIXTURE"
EOF
chmod +x "$TMP/ffprobe.sh"

# fake HandBrakeCLI: counts invocations, writes the -o output, "succeeds".
cat > "$TMP/handbrake.sh" <<'EOF'
#!/bin/sh
# Log the full invocation (still one line per run — the counts hold)
# so the smoke can pin command-line contracts like the normalized
# Title tag (issue #72).
echo "run $*" >> "$HBLOG"
out=""; prev=""
for a in "$@"; do
  if [ "$prev" = "-o" ]; then out="$a"; fi
  prev="$a"
done
printf '%s\r' 'Encoding: task 1 of 1, 99.9 % (x fps)'
echo 'libhb: work result = 0'
[ -n "$out" ] && : > "$out"
exit 0
EOF
chmod +x "$TMP/handbrake.sh"

# Orchestrator-level env (ADR 0013): the config locator stays env —
# every behavioral knob moves into config.json below, because the
# smokes model the canonical deployment. HBLOG is fake-binary
# plumbing, not a watcher knob.
export HBLOG="$TMP/hb.log"; : > "$HBLOG"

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
  "$TMP/watcher" -config-dir "$CFG" -input-dir "$IN" -output-dir "$OUT" > "$1" 2>&1 &
  WPID=$!
}

wait_for() {  # wait_for <condition-cmd> <desc>
  for _ in $(seq 1 60); do
    if [ "$(eval "$1")" = "yes" ]; then return 0; fi
    sleep 0.5
  done
  echo "FAIL: timed out waiting for: $2"; return 1
}

invocations() { wc -l < "$HBLOG" | tr -d ' '; }

echo "== build =="
(cd "$REPO/watcher" && go build -o "$TMP/watcher" ./cmd/watcher)

echo "== run 1: encode =="
printf 'media-bytes-v1' > "$IN/movie.mkv"
run_watcher "$TMP/run1.log"
wait_for '[ -e "$OUT/movie.m4v" ] && echo yes || echo no' "published output"
# ADR 0013's pin: the smoke models the canonical config.json
# deployment — zero deprecation warnings in the log.
[ -z "$(grep "deprecation:" "$TMP/run1.log" || true)" ] \
  || { echo "FAIL: the smoke set a deprecated env knob:"; grep "deprecation:" "$TMP/run1.log"; exit 1; }
COUNT1=$(invocations)
kill -TERM $WPID; wait $WPID 2>/dev/null || true
echo "run1: invocations=$COUNT1 (want 1)"

echo "== run 2: restart must skip =="
run_watcher "$TMP/run2.log"
sleep 4
if [ "$(invocations)" != "$COUNT1" ]; then
  echo "FAIL: restart re-encoded"; exit 1
fi
grep -q "skip: output exists and source unchanged" "$TMP/run2.log" \
  || { echo "FAIL: no skip log in run 2"; exit 1; }
# The Title tag rides the command line, matching the saved name
# (issue #72, ADR 0020) — the fake's invocation log proves it.
grep -q -- "--metadata title=movie" "$HBLOG" \
  || { echo "FAIL: the invocation carries no normalized Title tag"; exit 1; }
kill -TERM $WPID; wait $WPID 2>/dev/null || true
echo "run2: skipped (invocations=$COUNT1)"

echo "== run 3: upgrade source while down -> re-encode =="
printf 'media-bytes-v2-much-longer-higher-quality-rip' > "$IN/movie.mkv"
run_watcher "$TMP/run3.log"
wait_for '[ "$(invocations)" -ge 2 ] && echo yes || echo no' "re-encode of upgraded source"
sleep 2
kill -TERM $WPID; wait $WPID 2>/dev/null || true
COUNT3=$(invocations)
echo "run3: invocations=$COUNT3 (want $((COUNT1 + 1)))"

echo "== run 4: skip on the new fingerprint =="
run_watcher "$TMP/run4.log"
sleep 4
COUNT4=$(invocations)
kill -TERM $WPID; wait $WPID 2>/dev/null || true
if [ "$COUNT4" != "$COUNT3" ]; then
  echo "FAIL: post-upgrade restart re-encoded"; exit 1
fi
grep -q "skip: output exists and source unchanged" "$TMP/run4.log" \
  || { echo "FAIL: no skip log in run 4"; exit 1; }
echo "run4: skipped (invocations=$COUNT4)"

J="$OUT/.history.jsonl"
[ -f "$J" ] || { echo "FAIL: journal missing"; exit 1; }
ENTRIES=$(wc -l < "$J" | tr -d ' ')
[ "$ENTRIES" -eq 2 ] || { echo "FAIL: journal has $ENTRIES entries, want 2"; exit 1; }
grep -q '"witnessed": *true' "$J" || { echo "FAIL: no witnessed entry"; exit 1; }

# The operator's tooling moves finished encodes out of the output
# tree (issue #62, ADR 0016): the encoded file leaves its published
# path, and the journal — not the file — vouches completion.
echo "== run 5: the encoded file moves on =="
rm -f "$OUT/movie.m4v"
run_watcher "$TMP/run5.log"
sleep 4
COUNT5=$(invocations)
kill -TERM $WPID; wait $WPID 2>/dev/null || true
if [ "$COUNT5" != "$COUNT4" ]; then
  echo "FAIL: a moved completion re-encoded (invocations=$COUNT5, want $COUNT4)"; exit 1
fi
grep -q "skip: journaled complete, the encoded file has moved on" "$TMP/run5.log" \
  || { echo "FAIL: no moved-on skip line in run 5"; exit 1; }
# The completion still shows in the journal — the Recent completions
# list reads exactly this file.
grep -q '"output_path": *"' "$J" || { echo "FAIL: journal lost the moved file's entry"; exit 1; }
echo "run5: journaled complete, moved on — zero encodes (invocations=$COUNT5)"

echo "SMOKE OK: encode=$COUNT1 restart-skip=$COUNT1 upgrade-reencode=$COUNT3 stable-skip=$COUNT4 moved-on-skip=$COUNT5"
