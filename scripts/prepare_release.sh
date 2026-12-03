#!/usr/bin/env bash
set -euo pipefail
# =============================================================================
# prepare_release.sh - bump VERSION and roll CHANGELOG.md's [Unreleased] section
# into a dated entry, commit and push (no tag: scripts/release.sh does that).
#
#   make prepare-release VERSION=0.1.0
# =============================================================================
cd "$(dirname "${BASH_SOURCE[0]}")/.."
VERSION="${VERSION:?VERSION is required, e.g. make prepare-release VERSION=0.1.0}"

if ! git diff --quiet || ! git diff --cached --quiet; then
  echo "Error: uncommitted changes present; commit or stash them first." >&2
  exit 1
fi
if grep -q "^## \[${VERSION}\]" CHANGELOG.md; then
  echo "Error: CHANGELOG.md already has an entry for [${VERSION}]." >&2
  exit 1
fi
if ! awk '/^## \[Unreleased\]/{f=1; next} /^## \[/{if(f) exit} f{if ($0 !~ /^[[:space:]]*$/) found=1} END{exit !found}' CHANGELOG.md; then
  echo "Error: CHANGELOG.md's [Unreleased] section is empty." >&2
  exit 1
fi

echo "${VERSION}" > VERSION
DATE="$(date +%Y-%m-%d)"
awk -v ver="$VERSION" -v date="$DATE" '
  /^## \[Unreleased\]/ { print "## [Unreleased]"; print ""; print "## [" ver "] - " date; next }
  { print }
' CHANGELOG.md > CHANGELOG.md.tmp && mv CHANGELOG.md.tmp CHANGELOG.md

mkdir -p build
awk -v ver="$VERSION" '
  $0 ~ "^## \\[" ver "\\]" { found=1; next }
  /^## \[/ { if (found) exit }
  found { print }
' CHANGELOG.md > build/release-notes.md

scripts/sync_version.sh
git add VERSION CHANGELOG.md wails.json
git commit -m "chore(release): v${VERSION}"
git push origin HEAD
echo "Prepared v${VERSION}: VERSION, CHANGELOG.md, wails.json updated and pushed; notes in build/release-notes.md."
