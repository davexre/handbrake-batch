#!/usr/bin/env bash
# ---------------------------------------------------------------------------
# Golden oracle for the Selection policy port (workstream: absorb hbbatch).
#
# Extracts the CURRENT selection functions from the repo's hbbatch script
# and runs them against every case_*.json fixture, emitting a golden file
# that the Go test (selection_test.go) compares against. Because the
# functions are extracted from the live script — not copied — the oracle
# always characterizes the real bash contract, not a stale duplicate.
#
# Requires: bash, jq. Regenerate after changing hbbatch:
#
#     ./oracle.sh > golden.txt
#
# Then run: go test ./internal/selection/
# ---------------------------------------------------------------------------
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
HBBATCH="${1:-${SCRIPT_DIR}/../../../../hbbatch}"

if [[ ! -f "$HBBATCH" ]]; then
    echo "ERROR: hbbatch not found: $HBBATCH" >&2
    exit 1
fi

# Byte-wise, deterministic text processing.
export LC_ALL=C

# Extract the selection functions from the live hbbatch script. Each
# function block runs from its "name()" line to the first column-0 "}".
tmp="$(mktemp)"
trap 'rm -f "$tmp"' EXIT

for fn in normalize_language is_english_language get_stream_language \
          get_stream_title is_forced_subtitle select_audio_track \
          select_subtitle; do
    if ! sed -n "/^${fn}()/,/^}/p" "$HBBATCH" >>"$tmp"; then
        echo "ERROR: failed to extract ${fn}() from $HBBATCH" >&2
        exit 1
    fi
done

# shellcheck source=/dev/null
source "$tmp"

for f in "${SCRIPT_DIR}"/case_*.json; do
    name="$(basename "$f" .json)"
    name="${name#case_}"
    probe="$(cat "$f")"

    echo "case ${name}"

    # select_audio_track echoes NO_AUDIO and returns 1 when a file has no
    # audio streams; hbbatch's caller skips the file at that point without a
    # subtitle decision, mirrored here as "subtitle=-".
    audio="$(select_audio_track "$probe")"
    rc=$?
    echo "audio=${audio}"
    if [[ $rc -ne 0 ]]; then
        echo "subtitle=-"
        continue
    fi

    # Mirror hbbatch's caller: a WARNING_NO_ENGLISH audio selection flips
    # the subtitle path from forced-track to full-English-track.
    english_audio="yes"
    reason="$(printf '%s' "$audio" | cut -d'|' -f3)"
    if [[ "$reason" == "WARNING_NO_ENGLISH" ]]; then
        english_audio="no"
    fi

    sub="$(select_subtitle "$probe" "$english_audio")"
    echo "subtitle=${sub}"
done
