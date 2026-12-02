#!/usr/bin/env bash
set -euo pipefail
# Writes the version from the VERSION file into wails.json (productVersion), the
# only other place that carries it; the Makefile patches the built Info.plist from VERSION.
cd "$(dirname "${BASH_SOURCE[0]}")/.."
VERSION="$(tr -d '\r\n' < VERSION)"
python3 - "$VERSION" <<'PY'
import json, sys
version = sys.argv[1]
with open("wails.json", encoding="utf-8") as f:
    cfg = json.load(f)
cfg["info"]["productVersion"] = version
with open("wails.json", "w", encoding="utf-8") as f:
    json.dump(cfg, f, ensure_ascii=False, indent=2)
    f.write("\n")
PY
echo "wails.json productVersion = ${VERSION}"
