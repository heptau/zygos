#!/usr/bin/env bash
set -euo pipefail
# =============================================================================
# gen_winget_manifest.sh - generate the three winget-pkgs manifest files for the NSIS installer
# (make dist-windows-installer) from build/dist/checksums.txt.
#
# Output: build/dist/winget/manifests/h/heptau/Zygos/<version>/ (the layout of microsoft/winget-pkgs).
# No "Icons" block on purpose: winget-pkgs rejects it for unverified publishers.
# The one installer carries x64 and arm64, so both architectures point at the same file.
# Package identifier: heptau.Zygos
# =============================================================================
cd "$(dirname "${BASH_SOURCE[0]}")/.."

VERSION="$(tr -d '\r\n' < VERSION)"
DIST="build/dist"
SUMS="${DIST}/checksums.txt"
PACKAGE_ID="heptau.Zygos"
OUT_DIR="${DIST}/winget/manifests/h/heptau/Zygos/${VERSION}"
GITHUB="https://github.com/heptau/zygos"
SCHEMA_VERSION="1.6.0"
SETUP="Zygos-windows-setup.exe"

[[ -f "$SUMS" ]] || { echo "Error: ${SUMS} not found (run make dist)" >&2; exit 1; }
SHA="$(grep "  ${SETUP}$" "$SUMS" | awk '{print toupper($1)}')"
[[ -n "$SHA" ]] || { echo "Error: no checksum for ${SETUP} in ${SUMS}" >&2; exit 1; }

mkdir -p "$OUT_DIR"

cat > "${OUT_DIR}/${PACKAGE_ID}.yaml" <<YAML
# Created with gen_winget_manifest.sh
PackageIdentifier: ${PACKAGE_ID}
PackageVersion: ${VERSION}
DefaultLocale: en-US
ManifestType: version
ManifestVersion: ${SCHEMA_VERSION}
YAML

cat > "${OUT_DIR}/${PACKAGE_ID}.installer.yaml" <<YAML
# Created with gen_winget_manifest.sh
PackageIdentifier: ${PACKAGE_ID}
PackageVersion: ${VERSION}
InstallerLocale: en-US
Platform:
  - Windows.Desktop
MinimumOSVersion: 10.0.0.0
InstallerType: nullsoft
Scope: machine
InstallModes:
  - interactive
  - silent
  - silentWithProgress
UpgradeBehavior: install
Installers:
  - Architecture: x64
    InstallerUrl: ${GITHUB}/releases/download/v${VERSION}/${SETUP}
    InstallerSha256: ${SHA}
  - Architecture: arm64
    InstallerUrl: ${GITHUB}/releases/download/v${VERSION}/${SETUP}
    InstallerSha256: ${SHA}
ManifestType: installer
ManifestVersion: ${SCHEMA_VERSION}
YAML

cat > "${OUT_DIR}/${PACKAGE_ID}.locale.en-US.yaml" <<YAML
# Created with gen_winget_manifest.sh
PackageIdentifier: ${PACKAGE_ID}
PackageVersion: ${VERSION}
PackageLocale: en-US
Publisher: heptau
PublisherUrl: https://github.com/heptau
PublisherSupportUrl: ${GITHUB}/issues
PackageName: Zygos
PackageUrl: https://zygos.80.cz/
License: MIT
LicenseUrl: ${GITHUB}/blob/main/LICENSE
ShortDescription: Local monitor of Bluetooth smart scales with export for AI agents
Tags:
  - bluetooth
  - smart-scale
  - health
  - weight
  - mcp
ManifestType: defaultLocale
ManifestVersion: ${SCHEMA_VERSION}
YAML

echo "==> winget manifests generated: ${OUT_DIR}"
