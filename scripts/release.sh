#!/usr/bin/env bash
set -euo pipefail
# =============================================================================
# release.sh - publish a release prepared with `make prepare-release`.
#
# Without --publish it only checks everything and prints what it WOULD do.
# With --publish it (1) builds the macOS archives, (2) commits and tags,
# (3) pushes, (4) creates the GitHub release with the archives, (5) copies the
# cask into your clone of the Homebrew tap and pushes it.
#
#   scripts/release.sh              # dry run
#   scripts/release.sh --publish    # really do it
#
# Environment: GITHUB_REPO (heptau/zygos), TAP_DIR (path of a clone of
# heptau/homebrew-tap; default ../homebrew-tap). Needs `gh auth login` with push
# access to both repositories. Publishing is outward-facing and not undoable:
# run it yourself, deliberately.
# =============================================================================
cd "$(dirname "${BASH_SOURCE[0]}")/.."

PUBLISH=0
[[ "${1:-}" == "--publish" ]] && PUBLISH=1

VERSION="$(tr -d '\r\n' < VERSION)"
GITHUB_REPO="${GITHUB_REPO:-heptau/zygos}"
TAP_DIR="${TAP_DIR:-../homebrew-tap}"
DIST="build/dist"
TAG="v${VERSION}"

say() { echo "==> $*"; }
fail() { echo "Error: $*" >&2; exit 1; }

grep -q "^## \[${VERSION}\]" CHANGELOG.md || fail "CHANGELOG.md has no entry for ${VERSION}; run make prepare-release VERSION=${VERSION}"
[[ -f build/release-notes.md ]] || fail "build/release-notes.md is missing; run make prepare-release VERSION=${VERSION}"
[[ "$(git rev-parse --abbrev-ref HEAD)" == "main" ]] || fail "not on the main branch"
git ls-remote --tags origin "refs/tags/${TAG}" 2>/dev/null | grep -q . && fail "tag ${TAG} already exists on the remote"
command -v gh >/dev/null || fail "gh (GitHub CLI) is not installed"
gh auth status >/dev/null 2>&1 || fail "gh is not logged in (gh auth login)"
[[ -d "$TAP_DIR/Casks" ]] || fail "the Homebrew tap clone was not found at ${TAP_DIR} (set TAP_DIR)"

if [[ $PUBLISH -eq 0 ]]; then
  say "Dry run for ${TAG} on ${GITHUB_REPO}. Everything checked above passed."
  say "It would: make dist-mac; commit VERSION/CHANGELOG/wails.json; tag ${TAG}; push; gh release create; copy ${DIST}/zygos.rb to ${TAP_DIR}/Casks/ and push."
  say "Run again with --publish to do it."
  exit 0
fi

say "Building the macOS archives..."
make dist-mac
[[ -f "${DIST}/Zygos-macOS-arm64.zip" && -f "${DIST}/Zygos-macOS-x64.zip" && -f "${DIST}/zygos.rb" ]] || fail "the build did not produce the archives and the cask"

say "Committing and tagging ${TAG}..."
git add VERSION CHANGELOG.md wails.json
git commit -m "chore(release): ${TAG}" || true
git tag -a "${TAG}" -m "Zygos ${VERSION}"
git push origin HEAD "${TAG}"

say "Creating the GitHub release..."
gh release create "${TAG}" --repo "${GITHUB_REPO}" --title "Zygos ${VERSION}" --notes-file build/release-notes.md \
  "${DIST}/Zygos-macOS-arm64.zip" "${DIST}/Zygos-macOS-x64.zip" "${DIST}/checksums.txt"

say "Updating the Homebrew tap..."
cp "${DIST}/zygos.rb" "${TAP_DIR}/Casks/zygos.rb"
git -C "${TAP_DIR}" add Casks/zygos.rb
git -C "${TAP_DIR}" commit -m "zygos ${VERSION}"
git -C "${TAP_DIR}" push
say "Done: ${TAG} is published."
