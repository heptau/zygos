#!/usr/bin/env bash
set -euo pipefail
# =============================================================================
# release.sh - build the macOS, Windows and Linux archives, tag, create the GitHub release and
# update the Homebrew tap.
#
# Called by: make release VERSION=X.Y.Z
# (make prepare-release has already bumped VERSION/CHANGELOG/wails.json and
# pushed that commit by the time this runs.)
#
# The cask is put into the tap through the GitHub API (no local clone of the
# tap, so a stale clone cannot make the push fail).
#
# Environment variables:
#   GITHUB_REPO         GitHub repo (default: heptau/zygos)
#   HOMEBREW_TAP_REPO   GitHub repo of the Homebrew tap (default: heptau/homebrew-tap)
#   HOMEBREW_TAP_CASK   Path of the cask inside the tap (default: Casks/zygos.rb)
#   WINGET_PKGS_FORK    Your fork of microsoft/winget-pkgs (default: heptau/winget-pkgs). A version-bump PR
#                       is opened from it once heptau.Zygos exists upstream; before that (the first
#                       submission is manual, see the note at the end) only the manifests are generated.
#                       "skip" leaves winget out. The fork is verified up front, before any build.
#
# Prerequisites: `gh auth login` with push access to both repositories and a
# clean tree on main, up to date with origin.
# =============================================================================
cd "$(dirname "${BASH_SOURCE[0]}")/.."

VERSION="${VERSION:-$(tr -d '\r\n' < VERSION)}"
GITHUB_REPO="${GITHUB_REPO:-heptau/zygos}"
TAP_REPO="${HOMEBREW_TAP_REPO:-heptau/homebrew-tap}"
TAP_CASK="${HOMEBREW_TAP_CASK:-Casks/zygos.rb}"
DIST="build/dist"
TAG="v${VERSION}"

say() { echo "==> $*"; }
fail() { echo "Error: $*" >&2; exit 1; }

echo "Zygos release - ${TAG}"
echo ""

grep -q "^## \[${VERSION}\]" CHANGELOG.md || fail "CHANGELOG.md has no entry for ${VERSION}; run make prepare-release VERSION=${VERSION}"
[[ -f build/release-notes.md ]] || fail "build/release-notes.md is missing; run make prepare-release VERSION=${VERSION}"
[[ "$(git rev-parse --abbrev-ref HEAD)" == "main" ]] || fail "not on the main branch"
if ! git diff --quiet || ! git diff --cached --quiet; then
  fail "uncommitted changes present; run make prepare-release VERSION=${VERSION} first, or commit/stash manually"
fi
git ls-remote --tags origin "refs/tags/${TAG}" 2>/dev/null | grep -q . && fail "tag ${TAG} already exists on the remote"
command -v gh >/dev/null || fail "gh (GitHub CLI) is not installed"
gh auth status >/dev/null 2>&1 || fail "gh is not logged in (gh auth login)"
gh api "repos/${TAP_REPO}" --jq '.permissions.push' 2>/dev/null | grep -q true || fail "no push access to ${TAP_REPO} (checked now, before the build)"
docker info >/dev/null 2>&1 || fail "Docker is not running (needed for the Linux build and the Windows installer)"

# winget: checked now so a misconfiguration stops the release before the long builds.
WINGET_PKGS_FORK="${WINGET_PKGS_FORK:-heptau/winget-pkgs}"
WINGET_PACKAGE_DIR="manifests/h/heptau/Zygos"
WINGET_NEW=0
if [[ "$WINGET_PKGS_FORK" != "skip" ]]; then
  INFO=$(gh api "repos/${WINGET_PKGS_FORK}" --jq '[.fork, .parent.full_name, .permissions.push] | @tsv' 2>/dev/null) \
    || fail "cannot access ${WINGET_PKGS_FORK} (fork it: gh repo fork microsoft/winget-pkgs --clone=false, or WINGET_PKGS_FORK=skip)"
  [[ "$INFO" == $'true\tmicrosoft/winget-pkgs\ttrue' ]] || fail "${WINGET_PKGS_FORK} must be a fork of microsoft/winget-pkgs with push access (got: ${INFO})"
  # A brand-new package goes through a different review: the first version is submitted by hand.
  gh api "repos/microsoft/winget-pkgs/contents/${WINGET_PACKAGE_DIR}" >/dev/null 2>&1 || WINGET_NEW=1
fi

say "Building the macOS, Windows and Linux archives (Linux runs in Docker)..."
make dist
ARCHIVES=(Zygos-macOS-arm64.zip Zygos-macOS-x64.zip Zygos-windows-x64.zip Zygos-windows-arm64.zip Zygos-windows-setup.exe Zygos-linux-x64.tar.gz Zygos-linux-arm64.tar.gz)
ASSETS=()
for f in "${ARCHIVES[@]}" checksums.txt zygos.rb; do
  [[ -f "${DIST}/${f}" ]] || fail "the build did not produce ${DIST}/${f}"
done
for f in "${ARCHIVES[@]}" checksums.txt; do ASSETS+=("${DIST}/${f}"); done

say "Tagging ${TAG}..."
if git tag -l "${TAG}" | grep -q .; then
  echo "    Local tag ${TAG} already exists - reusing."
else
  git tag -a "${TAG}" -m "Zygos ${VERSION}"
fi

say "Pushing tag ${TAG}..."
git push origin "${TAG}"

say "Creating the GitHub release..."
gh release create "${TAG}" --repo "${GITHUB_REPO}" --title "Zygos ${VERSION}" --notes-file build/release-notes.md \
  "${ASSETS[@]}"

say "Updating the Homebrew tap..."
CURRENT_SHA=$(gh api "repos/${TAP_REPO}/contents/${TAP_CASK}" --jq '.sha' 2>/dev/null || true)
CONTENT=$(base64 < "${DIST}/zygos.rb" | tr -d '\n')
if [[ -n "$CURRENT_SHA" ]]; then
  gh api "repos/${TAP_REPO}/contents/${TAP_CASK}" --method PUT -f message="zygos ${VERSION}" -f content="${CONTENT}" -f sha="${CURRENT_SHA}" >/dev/null
else
  gh api "repos/${TAP_REPO}/contents/${TAP_CASK}" --method PUT -f message="zygos ${VERSION}" -f content="${CONTENT}" >/dev/null
fi

WINGET_STATUS="skipped (WINGET_PKGS_FORK=skip)"
WINGET_DIR_SRC="$(pwd)/${DIST}/winget/${WINGET_PACKAGE_DIR}/${VERSION}"
if [[ "$WINGET_PKGS_FORK" != "skip" && "$WINGET_NEW" == 1 ]]; then
  WINGET_STATUS="heptau.Zygos is not in winget-pkgs yet: submit ${WINGET_DIR_SRC} by hand (see below)"
elif [[ "$WINGET_PKGS_FORK" != "skip" ]]; then
  say "Opening the winget-pkgs version-bump PR..."
  # Shallow, sparse clone of upstream (the full history is hundreds of MB); the branch is pushed to the fork.
  BRANCH="zygos-v${VERSION}"
  WORK="$(mktemp -d)"
  git clone --quiet --filter=blob:none --no-checkout --depth 1 https://github.com/microsoft/winget-pkgs.git "$WORK"
  (
    cd "$WORK"
    git sparse-checkout set --no-cone "${WINGET_PACKAGE_DIR}"
    git checkout -B "$BRANCH" origin/master
    mkdir -p "${WINGET_PACKAGE_DIR}"
    cp -r "${WINGET_DIR_SRC}" "${WINGET_PACKAGE_DIR}/"
    git add "${WINGET_PACKAGE_DIR}/${VERSION}"
    git -c user.name="zygos-release" -c user.email="noreply@zygos.80.cz" commit --quiet -m "New version: heptau.Zygos version ${VERSION}"
    git -c credential.helper= -c credential.helper='!gh auth git-credential' \
      push --quiet --force "https://github.com/${WINGET_PKGS_FORK}.git" "$BRANCH"
  )
  rm -r "$WORK"
  gh pr create --repo microsoft/winget-pkgs --head "${WINGET_PKGS_FORK%%/*}:${BRANCH}" --base master \
    --title "New version: heptau.Zygos version ${VERSION}" \
    --body "Automated submission from heptau/zygos's release process (scripts/release.sh)." \
    && WINGET_STATUS="PR opened against microsoft/winget-pkgs" || WINGET_STATUS="PR FAILED: submit ${WINGET_DIR_SRC} by hand"
fi

echo ""
echo "======================================================================"
echo "  Released: ${TAG}"
echo "  GitHub release: https://github.com/${GITHUB_REPO}/releases/tag/${TAG}"
echo "  Homebrew:       brew upgrade heptau/tap/zygos"
echo "  winget:         ${WINGET_STATUS}"
echo "======================================================================"
