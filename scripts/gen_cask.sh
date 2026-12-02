#!/usr/bin/env bash
set -euo pipefail
# =============================================================================
# gen_cask.sh - generate the Homebrew cask from build/dist/checksums.txt
#
# Needs both macOS archives and their checksums (make dist-mac makes them).
# Output: build/dist/zygos.rb  (copy it to Casks/zygos.rb of heptau/homebrew-tap)
# =============================================================================
cd "$(dirname "${BASH_SOURCE[0]}")/.."

VERSION="$(tr -d '\r\n' < VERSION)"
DIST="build/dist"
SUMS="${DIST}/checksums.txt"
CASK="${DIST}/zygos.rb"
GITHUB="https://github.com/heptau/zygos"

[[ -f "$SUMS" ]] || { echo "Error: ${SUMS} not found (run make dist-mac)" >&2; exit 1; }
sha_for() { grep "  Zygos-macOS-${1}.zip$" "$SUMS" | awk '{print $1}'; }
SHA_ARM64="$(sha_for arm64)"
SHA_X64="$(sha_for x64)"
[[ -n "$SHA_ARM64" ]] || { echo "Error: no checksum for the arm64 archive in ${SUMS}" >&2; exit 1; }
[[ -n "$SHA_X64" ]] || { echo "Error: no checksum for the x64 archive in ${SUMS}" >&2; exit 1; }

cat > "$CASK" <<CASKEOF
cask "zygos" do
  version "${VERSION}"

  on_arm do
    sha256 "${SHA_ARM64}"

    url "${GITHUB}/releases/download/v#{version}/Zygos-macOS-arm64.zip"
  end
  on_intel do
    sha256 "${SHA_X64}"

    url "${GITHUB}/releases/download/v#{version}/Zygos-macOS-x64.zip"
  end

  name "Zygos"
  desc "Local monitor of Bluetooth smart scales with export for AI agents"
  homepage "https://zygos.80.cz/"

  depends_on macos: :ventura

  app "Zygos.app"
  # The same program is the command line tool: zygos import, zygos persons, zygos mcp ...
  binary "#{appdir}/Zygos.app/Contents/MacOS/Zygos", target: "zygos"

  postflight_steps do
    set_permissions "Zygos.app", "755", base: :appdir

    # The app is not notarized; without this Gatekeeper refuses to open the downloaded app.
    run "/usr/bin/xattr",
        args: ["-r", "-d", "com.apple.quarantine", "{{appdir}}/Zygos.app"]
  end

  uninstall quit: "cz.80.zygos"

  # Bundle ID is "cz.80.zygos". The app is sandboxed, so its data (the database)
  # lives in the container; zapping removes it for good.
  zap trash: [
    "~/Library/Caches/cz.80.zygos",
    "~/Library/Containers/cz.80.zygos",
    "~/Library/Preferences/cz.80.zygos.plist",
    "~/Library/Saved Application State/cz.80.zygos.savedState",
    "~/Library/WebKit/cz.80.zygos",
  ]

  caveats do
    <<~EOS
      Zygos listens to the Bluetooth broadcasts of your scale: allow Bluetooth for
      it when macOS asks. Your data stay on this Mac, in the app's sandbox container.

      The command line tool is linked as "zygos" (zygos import, zygos persons, zygos mcp).
      MCP configuration for AI agents: see Import in the app or https://zygos.80.cz/en/import.html
    EOS
  end
end
CASKEOF
echo "Homebrew cask written: ${CASK}"
