# Zygos

A local monitor of Bluetooth smart scales for the whole household. Zygos listens to the BLE broadcasts of your scale, keeps the **raw** measurements in a local SQLite database, works out who stepped on the scale, and calculates BMI, body composition, BMR and children's growth on the fly. No account, no cloud, no telemetry.

- Website and documentation: **https://zygos.80.cz/** ([English](https://zygos.80.cz/en/), [Česky](https://zygos.80.cz/cs/))
- Licence: MIT. Bundle id `cz.80.zygos`.

![Zygos overview](docs/assets/img/overview-en.webp)

## Features

- Raw readings only in the database; everything derived is computed at runtime (so a better formula improves the whole history).
- People are recognised from their weight history; unsure measurements wait in a queue; assignments can be corrected any time.
- Several scales with per-scale calibration (offset and scale factor); new scales wait for approval.
- Height history with estimates (WHO growth references), BMI-for-age percentile for children.
- Import from any source (JSON/CSV, the history export of the OKOK app, `zygos import`), manual entry, an MCP server (`zygos mcp`) for AI agents, and an optional Markdown export per person.
- Interface in nine languages (English, Czech, Spanish, German, Portuguese, French, Italian, Polish, Dutch; more are a JSON file away); light and dark theme.

**Status:** builds for macOS, Windows and Linux. Only macOS has been tried; the Windows and Linux builds are new and untested on real hardware.

### Supported scales and how far they are tested

Only the weight of OKOK / Chipsea scales has been **verified on a real scale**. Everything else is **prepared but untested**: it was written from public
descriptions of the protocols and checked only against frames captured by others and simulated conversations. It **needs testing on real scales** and will
probably need fixes or finishing (details differ between models and firmware).

| Scales | How Zygos gets the data | Status |
|---|---|---|
| OKOK / Chipsea (Yoda0, Yoda1, Chipsea-BLE), "C0" frames | listens to broadcasts | weight **verified**; no impedance in these broadcasts |
| OKOK "V20" frames | listens to broadcasts | untested (synthetic frames only) |
| Xiaomi Mi Smart Scale 1 / 2, Mi Body Composition Scale 2 | listens to broadcasts | untested |
| Xiaomi S200 / S400 / S400 Pro | encrypted broadcasts (enter the bindkey and MAC) | untested |
| Renpho / QN / Lefu (ES-CS20M, Elis 1, ...) | connects to the scale | untested; JieLi-challenge units and scrambled resistance not done |
| Beurer / Sanitas, Bluetooth-standard (BF 105 ... 1000, SBF 72 ... 77) | connects to the scale | untested |
| Beurer / Sanitas, older protocol (BF 700 / 710 / 800, SBF 70, Silvercrest SBF 75) | connects to the scale | untested; stored measurements not read |

**If you own one of the untested scales, trying it is the most useful help.** Broadcasting scales: `zygos sniff` capture. Scales Zygos connects to: start the app with
a log (`open -n --stdout /tmp/zygos.log --stderr /tmp/zygos.log /Applications/Zygos.app`), approve the scale, step on it and send the log with what the display showed
as an [issue](https://github.com/heptau/zygos/issues). Protocols and sources: [internal/device/PROTOCOLS.md](internal/device/PROTOCOLS.md); more on the website under
[Devices](https://zygos.80.cz/en/devices.html).

## Install

### macOS 13+

```bash
brew install --cask heptau/tap/zygos
```

or download `Zygos-macOS-arm64.zip` (Apple Silicon) / `Zygos-macOS-x64.zip` (Intel) from the [latest release](https://github.com/heptau/zygos/releases/latest). Allow Bluetooth when macOS asks. See [Download](https://zygos.80.cz/#download).

### Windows 10+

Download `Zygos-windows-x64.zip` (or `-arm64`) from the [latest release](https://github.com/heptau/zygos/releases/latest), unzip and run `Zygos.exe`. It is not signed: SmartScreen may warn (More info, Run anyway). It needs the WebView2 runtime (part of Windows 11).

### Linux

Download `Zygos-linux-x64.tar.gz` (or `-arm64`) from the [latest release](https://github.com/heptau/zygos/releases/latest), unpack and run `./zygos`. It needs GTK 3, WebKitGTK 4.1 (`libwebkit2gtk-4.1-0`) and a running BlueZ.

`checksums.txt` in the release has the SHA-256 sums of all archives.

## Build from source

You need Go (the version in `go.mod`), the Wails CLI (`make` installs it if missing) and, on macOS, Xcode command line tools. Node.js is only needed to run the frontend unit tests.

```bash
make check               # go vet + tests + JS tests + cross-compile checks for linux and windows
make build-mac-arm64     # sandboxed, signed build/bin/Zygos.app (MAC_ARCH: build-mac-intel)
make dist-mac            # both macOS archives in build/dist
make dist-windows        # Windows zips (cross-compiled from macOS)
make dist-linux          # Linux tar.gz (built in Docker, Wails needs CGO + GTK/WebKitGTK)
make dist                # all of them + checksums.txt + Homebrew cask
```

The App Sandbox is only enforced for a *signed* build, and an ad-hoc signature (`-`) is not enough: `make` creates a self-signed certificate "Zygos Local Signing" in your login keychain on first use. Use `MAC_SIGN_IDENTITY="Apple Distribution: ..."` for a real identity.

### Develop the GUI without building the app

```bash
go run ./cmd/zygos-dev --seed
```

serves `frontend/` live and the same Go facade over HTTP (loopback only) with a demo household and a simulated scale; open the printed address in a browser. See [AGENTS.md](AGENTS.md) for the architecture and the conventions.

## Command line

The same executable is the command line tool (`zygos` when installed with Homebrew, otherwise `Zygos.app/Contents/MacOS/Zygos`):

```bash
zygos persons                          # who is stored (JSON)
zygos import [--dry-run] < data.json   # import; also --format csv|okok --person SLUG, --schema
zygos mcp                              # Model Context Protocol server on stdin/stdout
zygos sniff [--min-rssi -70] [--name TEXT] [--all] [--repeat] [--seconds N]   # print Bluetooth packets, decode known scales
zygos info                             # data directory and sandbox status
```

## Bluetooth permissions

| System | What is needed |
|---|---|
| macOS | The app asks on first launch (`NSBluetoothAlwaysUsageDescription`); the sandbox entitlement `com.apple.security.device.bluetooth` is set. For `zygos sniff`, run it from Terminal.app: the permission belongs to the program that started it, and an editor or agent shell may not have the usage description. |
| Linux | BlueZ must be running; your user needs access to the Bluetooth adapter (usually membership of the `bluetooth` group or a permissive D-Bus policy). Builds are published with each release. |
| Windows | Windows 10+ with a Bluetooth LE adapter; no extra permission. Builds are published with each release. |

The macOS web view that draws the window needs the sandbox permission "outgoing connections" (`network.client`); Zygos itself opens no outgoing connections. It has an optional web server (Settings, off by default, `network.server`) that shows the window in a browser on your network: no password, only the address ranges you allow; anybody in them can see and change all data.

## Where the data are

The macOS app is sandboxed: `~/Library/Containers/cz.80.zygos/Data/Library/Application Support/Zygos/scale.db`. On other systems `$XDG_DATA_HOME/zygos` or `%AppData%\Zygos`. Override with `--data-dir`.

## Releasing

`make prepare-release VERSION=X.Y.Z`, review and commit, then `scripts/release.sh` (a dry run) and `scripts/release.sh --publish` to build, tag, create the GitHub release and update the Homebrew tap. Publishing is deliberate and manual.

## Project layout

```
cmd/zygos-dev/        development server for the GUI (not shipped)
internal/store/       SQLite: schema, migrations, plain SQL access
internal/metrics/     calibration, height estimates, BIA equations, WHO tables
internal/matcher/     who is it? (pure function + store-backed assign)
internal/device/      scale drivers           internal/session/  weighing stabiliser
internal/pipeline/    advertisement -> driver -> approval -> stored measurement
internal/importer/    the import format      internal/mcpserver/ MCP server
internal/exporter/    Markdown export        internal/platform/  data dir, folder bookmarks
internal/api/         the facade the GUI calls (testable without Wails)
frontend/             plain ES modules, no build step
docs/                 the website (GitHub Pages, zygos.80.cz)
```

## Accuracy

Weight is measured; everything else is an estimate from published equations (Sun 2003, Janssen 2000, Mifflin-St Jeor, Schofield, WHO growth references) and will differ from the scale vendor's app. Read body composition as a trend. Zygos is not a medical device.
