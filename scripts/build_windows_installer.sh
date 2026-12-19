#!/usr/bin/env bash
set -euo pipefail
# =============================================================================
# build_windows_installer.sh - build the Windows NSIS installer (x64 + arm64 in ONE setup exe).
#
# winget wants a real installer, not a bare zip (the zips stay as they are). Wails
# cross-compiles both executables natively; only `makensis` runs in Docker, because
# Homebrew's makensis 3.12 arm64 bottle crashes on every Unicode installer
# (scripts/docker/nsis-build.Dockerfile).
#
# Output: build/dist/Zygos-windows-setup.exe (not signed)
# =============================================================================
cd "$(dirname "${BASH_SOURCE[0]}")/.."
command -v docker >/dev/null || { echo "Error: docker is needed for the installer build" >&2; exit 1; }
docker info >/dev/null 2>&1 || { echo "Error: the Docker daemon is not running" >&2; exit 1; }

VERSION="$(tr -d '\r\n' < VERSION)"
WAILS="${WAILS:-$(command -v wails 2>/dev/null || echo "$(go env GOPATH)/bin/wails")}"
BIN="build/bin"
INST="build/windows/installer"
DIST="build/dist"
mkdir -p "$DIST" "$BIN"

for arch in amd64 arm64; do
  echo "==> Zygos.exe (windows/${arch})"
  # -nsis only makes Wails write installer/wails_tools.nsh (version, WebView2 bootstrapper); its own
  # makensis call fails on Apple Silicon, hence the tolerant "|| true" and the real compile below.
  "$WAILS" build -platform "windows/${arch}" -webview2 embed -nsis -o "Zygos-${arch}.exe" \
    -ldflags "-X main.version=${VERSION}" || true
  [[ -f "${BIN}/Zygos-${arch}.exe" ]] || { echo "Error: ${BIN}/Zygos-${arch}.exe was not built" >&2; exit 1; }
done
[[ -f "${INST}/wails_tools.nsh" ]] || { echo "Error: Wails did not write ${INST}/wails_tools.nsh" >&2; exit 1; }

# A non-ASCII copyright ("Zbyněk") breaks NSIS's own parser.
python3 - "${INST}/wails_tools.nsh" <<'PY'
import re, sys, unicodedata
p = sys.argv[1]
s = open(p, encoding="utf-8").read()
def ascii_(m):
    t = unicodedata.normalize("NFKD", m.group(2)).encode("ascii", "ignore").decode()
    return m.group(1) + '"' + t + '"'
s = re.sub(r'^( *!define INFO_COPYRIGHT +)"(.*)"', ascii_, s, flags=re.M)
open(p, "w", encoding="utf-8").write(s)
PY

echo "==> Compiling the installer (Docker)"
docker build -q -t zygos-nsis-builder -f scripts/docker/nsis-build.Dockerfile scripts/docker >/dev/null
docker run --rm -v "$(pwd)/build":/work/build zygos-nsis-builder \
  makensis -DARG_WAILS_AMD64_BINARY=/work/build/bin/Zygos-amd64.exe \
           -DARG_WAILS_ARM64_BINARY=/work/build/bin/Zygos-arm64.exe \
           /work/build/windows/installer/project.nsi
mv "${BIN}/Zygos-setup.exe" "${DIST}/Zygos-windows-setup.exe"
echo "Done: ${DIST}/Zygos-windows-setup.exe"
