#!/bin/bash
# changelog-section.sh — generate ONE release section of CHANGELOG.md
# from the commit subjects and bodies in a range (ADR 0005). Called by
# scripts/release.sh; runnable directly for inspection:
#
#   scripts/changelog-section.sh <range> <version> <build>
#
#   <range>  a git log range ("v0.9.0..HEAD") or empty for the whole
#            history (the first release has no previous tag).
#
# Sections are grouped by conventional-commit prefix — workstream
# features under Added, fixes under Fixed — and each entry carries its
# body, because the repo writes commit bodies as rationale by design:
# the changelog maintains itself and reads like the ledger. Merge
# commits are excluded; their content lives in the commits.
#
# Bash 3.2 compatible (macOS /bin/bash): no bash-4 constructs, no
# nested-$( ) quoting.
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
cd "$REPO"

RANGE="${1:-}"
VERSION="${2:?usage: changelog-section.sh <range> <version> <build>}"
BUILD="${3:?usage: changelog-section.sh <range> <version> <build>}"
TODAY="$(date +%Y-%m-%d)"

echo "## $VERSION — $TODAY"
echo ""
echo "Build: \`$BUILD\`"

# The separators are real control bytes: git's --format speaks hex
# escapes (%x1f/%x1e), and BWK awk does not process octal escapes in
# string literals — so the bytes reach awk via -v and printf, not via
# "\036" text.
git log --no-merges ${RANGE} --format='%s%x1f%b%x1e' \
| awk -v RS="$(printf '\036')" -v FS="$(printf '\037')" '
  NF >= 1 {
    # git appends a newline after each record terminator, so every
    # record after the first begins with one; trim it or the prefix
    # classification and the bullet rendering both break.
    subj = $1
    sub(/^[\n\r]+/, "", subj)
    if (subj == "") next
    body = (NF >= 2 ? $2 : "")
    gsub(/^[\n\r]+/, "", body)
    gsub(/\n+$/, "", body)

    cat = "Internal"
    if (subj ~ /^feat:/)            cat = "Added"
    else if (subj ~ /^fix:/)        cat = "Fixed"
    else if (subj ~ /^docs:/)       cat = "Documentation"

    n = split(body, lines, "\n")
    out = ""
    for (i = 1; i <= n; i++) {
      if (lines[i] == "") out = out "\n"
      else out = out "  " lines[i] "\n"
    }
    entries[cat] = entries[cat] "- **" subj "**\n" out "\n"
    count[cat]++
  }
  END {
    order[1] = "Added"; order[2] = "Fixed"
    order[3] = "Documentation"; order[4] = "Internal"
    for (i = 1; i <= 4; i++) {
      c = order[i]
      if (count[c] > 0) {
        print ""
        print "### " c
        print ""
        printf "%s", entries[c]
      }
    }
  }
'
