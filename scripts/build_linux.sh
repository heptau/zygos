#!/usr/bin/env bash
set -euo pipefail
# =============================================================================
# build_linux.sh - build the Linux archives (amd64 and arm64) inside Docker.
#
# Wails needs CGO with GTK 3 and WebKitGTK, so Linux cannot be cross-compiled from
# macOS; the build runs in a Debian container (build/linux/Dockerfile). The amd64
# image runs under emulation on Apple Silicon, so it is slow the first time.
#
# Output: build/dist/Zygos-linux-x64.tar.gz, build/dist/Zygos-linux-arm64.tar.gz
# =============================================================================
cd "$(dirname "${BASH_SOURCE[0]}")/.."
command -v docker >/dev/null || { echo "Error: docker is needed for the Linux build" >&2; exit 1; }
docker info >/dev/null 2>&1 || { echo "Error: the Docker daemon is not running" >&2; exit 1; }

VERSION="$(tr -d '\r\n' < VERSION)"
DIST="build/dist"
mkdir -p "$DIST"

for pair in amd64:x64 arm64:arm64; do
  ARCH="${pair%%:*}"; NAME="${pair##*:}"
  echo "==> Linux ${ARCH}"
  IMAGE="zygos-build-linux-${ARCH}"
  # The tag golang:1.27-bookworm holds one architecture only in the local image store, so the base image is
  # pulled by the digest of the wanted architecture and given a per-architecture tag.
  DIGEST="$(docker manifest inspect golang:1.27-bookworm | python3 -c "
import json, sys
for m in json.load(sys.stdin)['manifests']:
    p = m['platform']
    if p['os'] == 'linux' and p['architecture'] == '${ARCH}':
        print(m['digest']); break
")"
  [[ -n "$DIGEST" ]] || { echo "Error: no ${ARCH} manifest for golang:1.27-bookworm" >&2; exit 1; }
  docker pull "golang@${DIGEST}"
  docker tag "golang@${DIGEST}" "zygos-base-${ARCH}"
  docker build --build-arg BASE="zygos-base-${ARCH}" -t "$IMAGE" build/linux
  OUT="build/linux-out-${ARCH}"
  mkdir -p "$OUT"
  # Module and build caches live in named volumes so repeated releases are fast.
  docker run --rm --platform "linux/${ARCH}" -v "$PWD":/src -v "zygos-gocache-${ARCH}:/root/.cache/go-build" \
    -v "zygos-gomod-${ARCH}:/go/pkg/mod" -e VERSION="$VERSION" -e OUT="$OUT" "$IMAGE" bash -c '
      set -e
      wails build -platform linux/'"${ARCH}"' -tags webkit2_41 -o Zygos -ldflags "-X main.version=${VERSION}"
      mkdir -p "$OUT" && cp build/bin/Zygos "$OUT/zygos"
    '
  tar -C "$OUT" -czf "${DIST}/Zygos-linux-${NAME}.tar.gz" zygos
done
