#!/bin/bash
# release.sh — cut a release (ADR 0005). A release is a gated,
# annotated semver tag plus a generated changelog section:
#
#   1. refuse anything but a clean tree on main
#   2. run the full gate: go vet + go test -race + both smokes
#   3. generate the CHANGELOG.md section (scripts/changelog-section.sh)
#      from the commits since the previous tag, and commit it
#   4. cut the annotated tag, recording the buildVersion it ships
#
# The script does not publish anything. Docker Hub publishing is
# issue #19's work and consumes exactly this tag; pushing is opt-in
# via --push, which pushes main and the tag.
#
# Usage: scripts/release.sh vX.Y.Z [--push]
#
# Version numbering is an operator call against the README's policy:
# fixes -> patch, features -> minor, behavior-contract changes -> major.
#
# Bash 3.2 compatible (macOS /bin/bash).
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
cd "$REPO"

die() { echo "RELEASE ABORTED: $*"; exit 1; }

VERSION="${1:-}"
FLAG="${2:-}"
[ -n "$VERSION" ] || die "usage: scripts/release.sh vX.Y.Z [--push]"
if ! [[ "$VERSION" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  die "version must be vX.Y.Z (plain semver; no pre-release suffixes)"
fi
if [ -n "$FLAG" ] && [ "$FLAG" != "--push" ]; then
  die "unknown flag '$FLAG' (only --push)"
fi

# --- Gate 1: a release is cut from clean main, nothing else. ---
BRANCH="$(git rev-parse --abbrev-ref HEAD)"
[ "$BRANCH" = "main" ] || die "releases are cut from main; currently on '$BRANCH'"
[ -z "$(git status --porcelain)" ] || die "working tree is not clean"
git fetch --tags origin --quiet
if git rev-parse "refs/tags/$VERSION" >/dev/null 2>&1; then
  die "tag $VERSION already exists"
fi

BUILD="$(sed -n 's/^const buildVersion = "\(.*\)"$/\1/p' watcher/cmd/watcher/main.go)"
[ -n "$BUILD" ] || die "could not read buildVersion from watcher/cmd/watcher/main.go"

# --- Gate 2: the full automated suite. The operator's soak is the
# workstream gate; this is the release gate. ---
echo "== gate: unit suite =="
(cd watcher && go vet ./... && go test -race ./...) || die "unit suite failed"
echo "== gate: durable-state smoke =="
scripts/smoke-durable-state.sh || die "durable-state smoke failed"
echo "== gate: web-ui smoke =="
scripts/smoke-web-ui.sh || die "web-ui smoke failed"

# --- Changelog: generated from the commits since the previous tag,
# committed before the tag so the tag points at the changelog. The
# section is generated from HEAD as it stands — the changelog commit
# itself lands after generation and is never self-included. ---
PREV="$(git describe --tags --abbrev=0 2>/dev/null || true)"
if [ -n "$PREV" ]; then
  RANGE="$PREV..HEAD"
else
  RANGE=""   # no previous tag: the first release carries the history
fi
echo "== changelog: $RANGE (range since $PREV) =="

SECTION="$(scripts/changelog-section.sh "$RANGE" "$VERSION" "$BUILD")"
[ -n "$SECTION" ] || die "changelog generator produced an empty section"

{
  cat <<'EOF'
# Changelog

Generated at each release by scripts/release.sh (ADR 0005): each
section is produced from the commit subjects and bodies since the
previous tag. Sections are generated — never hand-edited; if a
section is wrong, the fix belongs in the generator or the commits,
not in this file.
EOF
  echo ""
  echo "$SECTION"
  if [ -f CHANGELOG.md ]; then
    sed -n '/^## v/,$p' CHANGELOG.md
  fi
} > CHANGELOG.md.new
mv CHANGELOG.md.new CHANGELOG.md

git add CHANGELOG.md
git commit -m "docs: changelog for $VERSION" > /dev/null

# --- The tag: release identity. buildVersion (the date-string in the
# startup log) stays the build identity; the changelog ties the two. ---
git tag -a "$VERSION" -m "handbrake-batch $VERSION — build $BUILD"

echo ""
echo "RELEASE CUT: $VERSION (build $BUILD) — changelog committed, tag annotated."
# --- Push: opt-in, and never fire a pipeline that cannot run. The tag
# push is the publish workflow's trigger (ADR 0007); pushing it while
# the Docker Hub secrets are unprovisioned fires a known-broken
# workflow — exactly what happened at the v1.0.0 first fire (run
# 47235374820, empty docker login). Verify when gh can read secrets;
# otherwise ask the operator to confirm provisioning before the
# trigger leaves the machine. ---
if [ "$FLAG" = "--push" ]; then
  if command -v gh >/dev/null 2>&1 && gh secret list 2>/dev/null | grep -q '^DOCKERHUB_TOKEN'; then
    echo "provisioned: DOCKERHUB_TOKEN is set — the publish workflow is ready to fire."
  elif confirm "pushing the tag triggers the Docker publish workflow — are its secrets provisioned (scripts/provision-publish-credentials.sh)?"; then
    :
  else
    die "aborted before push. The tag $VERSION stands locally; provision the pipeline, then push with: git push origin main && git push origin $VERSION"
  fi
  git push origin main
  git push origin "$VERSION"
  echo "PUSHED: main and $VERSION."
else
  echo "NOT PUSHED. When ready: git push origin main && git push origin $VERSION"
fi
