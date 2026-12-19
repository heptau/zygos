# AI Context File for Zygos

Local desktop app (Go + Wails v2) that listens to BLE smart-scale broadcasts, stores raw measurements in SQLite,
computes health metrics on the fly and optionally exports per-person Markdown for AI agents.
Full specification and implementation plan: [SPEC.md](SPEC.md) (Czech). Repository: github.com/heptau/zygos,
bundle id `cz.80.zygos`, license MIT, website https://zygos.80.cz/ (source in `docs/`).

## Status
Steps 0-11 of SPEC.md section 7 are done (spike, skeleton, store, metrics incl. WHO tables, matcher, importer + CLI, exporter + folder access, i18n, GUI, MCP, scale pipeline). Step 12 (try a real scale) is open. Implemented so far: `internal/ble` (scanner),
`internal/platform` (data dir, sandbox detection), `internal/store` (SQLite), `internal/metrics` (calibration, height, BIA, BMR), `internal/matcher`, `internal/importer`, `internal/cli`, `internal/exporter`, `internal/i18n`, `internal/analysis`, `internal/api`, `internal/directory`, `internal/mcpserver`, `internal/device` (+`okok`, `miscale`), `internal/session`, `internal/pipeline`, a spike GUI listing seen BLE devices,
CLI `sniff` and `info`.

## Build / run
- `make check` - vet, tests, cross-vet for linux and windows.
- `make build-mac-arm64 [MAC_SIGN_IDENTITY="..."]` - sandboxed, signed `build/bin/Zygos.app`.
  Without `MAC_SIGN_IDENTITY` the Makefile creates a self-signed "Zygos Local Signing" certificate in the login
  keychain (ad-hoc `-` signing does NOT enable the sandbox).
- **Launch the app with `open build/bin/Zygos.app`**, not by running the binary from a terminal/agent session:
  macOS attributes the Bluetooth permission to the *responsible process*, and if that has no
  `NSBluetoothAlwaysUsageDescription` (e.g. Claude Code, an IDE) the app is killed with SIGABRT. The same applies to
  `Zygos.app/Contents/MacOS/Zygos sniff`: run it from Terminal.app/iTerm, which carry the usage description.
- Debug logs of the GUI: `open -n --stdout /tmp/zygos.log --stderr /tmp/zygos.log build/bin/Zygos.app`.

## Spike findings (macOS sandbox, verified)
- Entitlements that work: `app-sandbox`, `device.bluetooth`, `files.user-selected.read-write`, `files.bookmarks.app-scope`, `cs.allow-jit` and
  **`network.client`**: WKWebView needs it, without it the WebKit WebContent/Networking processes crash and the window is empty (verified in step 8).
  Zygos itself opens no outgoing connections. `network.server` exists only for the optional web server (see "Web server notes"); it listens only when the user switched it on in Settings.
- Inside the sandbox `os.UserConfigDir()` resolves into `~/Library/Containers/cz.80.zygos/Data/Library/Application Support`;
  GUI and subcommands share it (same bundle id).
- `tinygo.org/x/bluetooth` on macOS starts the scan with AllowDuplicates=false (coalesces repeated advertisements), which
  is wrong for a broadcast scale. `internal/ble/scanner_darwin.go` therefore uses `cbgo` (CoreBluetooth) directly with
  AllowDuplicates=true; verified that changing payloads from the same device are delivered. Other platforms use tinygo.
- macOS gives a per-app CoreBluetooth UUID instead of a MAC address - never rely on MACs.

## Conventions
- Wails frontend is plain HTML/JS/CSS in `frontend/` (embedded, no npm). Go bindings on `App` in `app.go`.
- Raw data only in the DB; derived metrics are always computed at runtime. Export language is always English.
- Never use `rm -rf` in Makefile recipes (build output is produced in place by `wails build -clean`).

## internal/store notes
- `store.Open(path)` creates the directory, applies embedded `migrations/NNNN_*.sql` in order (add new files, never edit applied ones).
- Timestamps are stored UTC with fixed millisecond width (`2006-01-02T15:04:05.000Z`) so SQL string order == time order.
- `persons.data_rev` is bumped by triggers (measurements/height_logs, also for the *old* person on reassignment) and by
  `UpdatePerson`; the exporter compares it with the last exported revision per person. `DataVersion` (PRAGMA data_version on a
  dedicated connection) is the cheap poll for changes made by another process.
- `DeletePerson` keeps measurements and returns them to the queue (`unassigned`); the CHECK on person/status would otherwise reject
  `ON DELETE SET NULL`.
- Errors: `ErrNotFound`, `ErrDuplicate` (slug, device, `import_ref`), `ErrInvalid` (validation, CHECK/FK failures).
- `InTx` gives a transaction-bound `*Store`; no nesting. Write transactions use `BEGIN IMMEDIATE` (`_txlock=immediate`).
- Tests: `go test -race ./internal/store` (includes a second connection standing in for the CLI/MCP process).

## Scales and calibration
- `devices` is the scale registry (see SPEC.md 6J); `weight_offset_kg`/`weight_scale_factor` calibrate it. `measurements.weight_kg` is
  always RAW. Apply `metrics.Calibration{OffsetKg, ScaleFactor}.Apply(raw)` before any use: metrics, matcher, charts, export.
  Manual/imported measurements have no device and are not corrected. Never store a corrected weight.
- A trigger bumps `persons.data_rev` of everyone measured on a device when its calibration changes.

## internal/metrics notes
- `FormulaVersion` must be bumped whenever any equation changes. `Compute(Input)` takes the corrected weight; nil result fields mean
  "not computable" (never 0). No visceral fat / metabolic age by design (no public validated equations).
- `HeightAt(HeightProfile{Sex,BirthDate}, logs, date) (HeightEstimate{Cm,Source}, ok)`: a record within ±3 days is `measured`, everything else
  `estimated`. Between records the WHO height z-score is interpolated (flat reference for adults = linear); after the last record someone under 19 (`AdultAgeYears`; growth is derived from the birth date, never entered)
  keeps the last z-score fading 10 %/year, never below the last measurement; adults keep the last height; no records -> `ReferenceHeight(sex, age)`
  (WHO median, asymptote from 19 y). Exporter/GUI must show `Source` (estimated height makes BMI/composition indicative only).
- Reference tables are embedded CSVs (`sex,month,L,M,S`) parsed lazily (`refTable`): `data/who_height_for_age.csv` (months 0-228) and
  `data/who_bmi_for_age.csv` (61-228). Child BMI percentile/ideal weight use the BMI one (columns `sex,month,L,M,S`, months 61-228, WHO 2007 reference; origin in
  `data/README.md`). Tests either pin values from the real table or swap in a synthetic one via `useTable`.

## internal/matcher notes
- `Match(weight, at, []Person, Config) Result` is pure (weights are CORRECTED weights). Reference weight = median of the person's latest <= 3
  assigned (auto/manual) measurements of the last 30 days before `at` (else their last one); tolerance = `tolerance_kg + min(days*0.05, 2)`;
  auto-assign only if exactly one person fits and everyone else is >= 1.5 kg further away. `Result.Reason` (matched, no_history, no_candidate,
  ambiguous_multiple, ambiguous_close, invalid_weight, not_pending) and the ranked `Candidates` feed the GUI hint for queue items.
- Samples at or after `at` are ignored (a measurement is judged by what was known then). Boundary comparisons use `epsilon` (float noise).
- `Assign(ctx, st, id, cfg)` touches only `unassigned` measurements (never manual/ignored/auto); `RematchUnassigned` walks the queue oldest first
  in one transaction so earlier matches become history for later ones. Both look up the scale calibration of every compared measurement.
- Callers: BLE session after storing a reading (`Assign`), GUI "re-match queue" button (`RematchUnassigned`), also after creating a person or
  changing a calibration.

## internal/importer and internal/cli notes
- One documented format (`importer.Schema()`, JSON Schema, kept in sync with the Go types by `TestSchemaMatchesTypes`) is the only way data come in
  from outside (GUI import view, `zygos import`, later the MCP `import_data` tool). Import only ADDS: see SPEC.md 6F for the duplicate rules.
  Imported measurements have no device, so they are never calibrated, and they never go through the matcher (a person named -> `manual`,
  otherwise the queue).
- OKOK history export (`importer/okok.go`): the app exports `.xlsx` (one sheet: title `<name> - Measurement Data`, `Gender：`/`Age：`/`Height：` line, header `Date, Time, Weight(Kg), BMI, Fat(%) ...`, dates `MM/DD/YYYY`,
  times `HH:MM` local, `--` = missing). `ParseOKOK` (stdlib zip+XML, no dependency) imports only date, time and weight (kg or lb); the vendor's derived values are ignored because Zygos computes its own. `Parse` auto-detects
  `.xlsx` (`PK` header) or `--format okok`; `zygos import < file.xlsx` works, and the GUI's "Open file" converts it to CSV text (`OKOKToCSV`) plus a note (name, rows, dates, profile height, which is NOT imported). Re-importing
  the same file adds nothing (near-duplicate rule). Only one real export was available, so other app languages or units may need adjusting.
- Origin of imported data: `importer.Options.Origin` (`okok_app`, `csv`, `json`, `mcp`; detected by `importer.OriginOf`, the GUI passes the origin of a converted file as the 4th argument of `Preview/RunImport`) is stored in `measurements.driver`
  of imported rows, reported in `Result.Origin` ("Source: ..." in the import report) and shown as the scale name `import (OKOK app)` (`analysis.ScaleName`). Rows imported before this stay plain `import`.
- `importer.Import` runs in one `InTx`; `DryRun` rolls it back after computing the real result. Entries with errors are skipped, not fatal.
- `internal/cli`: `Import` / `Persons` take readers/writers and return exit codes (0 ok, 1 failure, 2 partial) so they are testable. Input is stdin
  only (the sandbox forbids arbitrary paths). `zygos import --schema` needs no database. Add new subcommands there and dispatch them in `main.go`.

## internal/exporter and folder access notes
- Export is OFF until a folder is chosen (`exporter.SetFolder`, settings `export_dir` + `export_dir_bookmark`). `exporter.New(Config{Store, Open: exporter.FolderOpener(st)})`;
  `Run(ctx)` in the GUI process only (it holds the folder grant): it syncs at start, on `Notify()` (in-process changes) and when `PRAGMA data_version`
  shows another process wrote (CLI/MCP), debounced. `Sync` rewrites only persons whose `data_rev` differs from the one stored in settings `export_state`;
  a changed folder, `metrics.FormulaVersion` or `formatVersion` rewrites everything. Renamed slug / deleted person -> old file removed.
- Files are written atomically (`.tmp` + rename) and only over files that start with the `generated_by: zygos` marker; foreign files are never
  overwritten or deleted (reported in `Report.Errors`). Output is deterministic and English; golden files in `internal/exporter/testdata`
  (`go test ./internal/exporter -update` regenerates them: review the diff). When the layout changes, bump `formatVersion`.
- Heights in the files: `~` = estimated (`metrics.HeightAt`), none = a record within 3 days. `current_height_cm` is the height at the latest measurement
  (not today's, which would change the file daily). Ignored and unassigned measurements are not exported.
- `platform.PickFolder` (darwin, cgo/ObjC) shows the folder panel and creates the security-scoped bookmark from the panel's own NSURL; `OpenFolder`
  resolves it and starts access (call `Access.Release()`); a stale bookmark comes back in `Access.Refreshed` (`FolderOpener` stores it). Outside the
  sandbox no bookmark exists and the path is used. Elsewhere `PickFolder` returns `ErrPickUnsupported` (GUI uses the Wails dialog). The behaviour
  inside the sandboxed .app across restarts still has to be verified with the GUI (step 8).

## i18n notes
- Only the GUI is translated (en, cs, es, de, pt, fr, it, pl, nl; the same set as the website); CLI, MCP and the Markdown export are always English. Catalogs: `internal/i18n/locales/<code>.json`, flat
  lower-case dot keys, `{name}` placeholders, plural families `key.one|few|other` (cs and pl need all three, the others one+other; `.other` is the base; fr uses `one` for 0 and 1; the CLDR pl "many" is folded into `other`).
- **Adding a string:** add the key to ALL catalogs in the same change (the 7 non-Czech translations were machine-written: native review welcome). `go test ./internal/i18n` fails on a missing/extra key, a missing plural form,
  a differing placeholder set, a duplicate key, and on a key used in `frontend/` (`data-i18n*="key"`, `t("key")`, `tn("key")`) that does not exist.
  A key missing at runtime falls back to English, then to the key itself.
- **Adding a language:** `locales/<code>.json`, an entry in `i18n.Languages`, its plural rule in `pluralForms`/`pluralForm` (and `pluralForm` in
  `frontend/i18n.js`), then let the tests tell what is missing.
- GUI flow: `i18n.Resolve(settings "language" ("auto" default), navigator.languages...)` -> `i18n.CatalogFor(lang)` to the frontend ->
  `setCatalog`, `applyDOM()` for static HTML, `t()`/`tn()` in scripts; numbers and dates via `formatNumber`/`formatDateTime` (Intl).
- Frontend tests: `make test-js` (`node --test tests/js/`; Node is a dev tool only). Tests live outside `frontend/` so they are not embedded.

## GUI notes (step 8)
- Layers: `internal/store` -> `internal/analysis` (corrected weights + metrics rows, shared by GUI and export) -> `internal/api` (the facade: every exported
  method is callable from JS as `window.go.api.API.X`, plain JSON in/out, errors as `"code: message"` -> `error.<code>` in the catalog) -> `app.go`
  (Wails host: events, dialogs, background scanner/exporter) -> `frontend/` (plain ES modules, no build step, no npm; `js/views/*` one file per view).
  `api` knows nothing of Wails (`Host` interface), so it is tested with a fake host (`internal/api`).
- **Dev loop without building the app:** `go run ./cmd/zygos-dev --seed` serves `frontend/` live plus the same facade over HTTP (`/_zygos/rpc/<Method>`, the handler of `internal/webserver`)
  with a demo household and a simulated scanner, loopback only; open the printed address in any browser (the Claude Browser pane works). Restart it after Go
  changes; frontend changes show on reload. The page must be reloaded (not just the hash changed) after a restart.
- The weight and BMI charts also draw a dashed "typical for the age" line (`Series.WeightReference/BMIReference`, `API.fillBMIReferences`): `metrics.ReferenceBMI` (WHO median BMI-for-age 5-<19 y, 22 for adults, none under 5)
  and weight = that BMI x (estimated height of that month)^2; nothing is drawn without measurements. It is a typical value, not a target. Both depend on sex (separate WHO tables; adults: BMI 22 / band 18.5-25
  for both). A shaded band (`ReferenceBMIBand`: WHO percentiles 5-95 for children, BMI 18.5-25 for adults, scaled by the same height) is drawn by `lineChart` from a series with `band: {lo, hi}`.
- Height percentile: `metrics.HeightPercentile` (WHO height-for-age, under 19 y) is shown ONLY for measured heights (`analysis.Row.HeightPercentile`, `PersonDTO.height_record_*` for the newest record); an estimated
  height follows the person's own curve, so its percentile would be circular. The USUAL RANGE of height is the 3rd-97th percentile (`ReferenceHeightBand`, `HeightRangeStatus` below/within/above; adults use the 19-year range, flat): shown as a band in the height chart, as
  "usual for the age" and a status tag on the overview card (status of the newest height RECORD, `PersonDTO.height_record_*`), and in the export (`Usual height range` line, status only for a measured height; column `Height percentile`; formatVersion 5).
- Navigation: no logo/title in the menu. Order: "People & height" (`#people`), the people indented under it (`#person/<id>`, one overview per person, no switching inside the view; `renderNavPeople` in `app.js`),
  Unassigned, Import, Scales; routes pass their argument to `view.render(el, arg)`. Weighing dialog (`js/live-dialog.js`): the pipeline emits `scale:live` (corrected weight, only on change, approved scales) and
  `measurement:new` (now with `scale_id`); the dialog shows one big number per scale, the person once stored, and vanishes 6-8 s after the last event. No toast for new measurements any more (the macOS notification stays).
- Charts are hand-written SVG (`frontend/js/charts.js`); series come from `Overview`, the height chart draws measured dots, the estimated line and the WHO
  median (dashed). Views refresh on the `data:changed` event unless the user is typing or a dialog is open.
- Visual check of the real window: `open build/bin/Zygos.app`, then capture only its window (find the id with CGWindowListCopyWindowInfo, `screencapture -l<id>`)
  instead of the whole screen.
- Menu bar, notifications and login item (macOS): `internal/platform/shell_darwin.{go,m,h}` (cgo: NSStatusItem, UserNotifications, SMAppService; stubs in `shell_other.go`, `ShellSupported()`),
  `shell.go` in the main package taps every event `host.Emit` sends (`onEvent`): a notification for `measurement:new` (assigned or not), `scale:found` and `scale:pending_weighing`, and the
  menu's first line shows the queue size. Texts come from the GUI catalog in the language resolved from the stored choice plus `system_languages` (remembered by `API.Bootstrap`);
  `language:changed` rebuilds the menu. Settings: `notifications` (on/off), `menu_bar` (the icon; `API.SetMenuBarIcon` emits `menubar:changed`, `shell.onEvent` builds or stops the item; default on) and the login item (`api.Shell`, `API.SetLaunchAtLogin`); the card is hidden where `Config.Shell` is nil.
  While the app is active a notification is not shown (the toasts are enough). NOT verified by eye: the menu bar item and a real notification (the status item was hidden behind a
  menu-bar manager on the dev machine); the app starts and runs. The export-folder picker and its bookmark across restarts must
  be tried by hand in the signed app (an NSOpenPanel cannot be driven from a script).
- `Store.Backup(path)` never lets SQLite touch the destination: `VACUUM INTO` a temp file in the data directory, then the bytes are copied into `path` (opened O_CREATE|O_TRUNC, NOT deleted first); the temp file is `.backup-*.tmp` next to `scale.db` (the system TMPDIR is NOT writable in the sandbox: "operation not permitted").
  A save panel only grants access to the chosen file; deleting it and letting SQLite recreate it failed with "unable to open database file (14)" in the sandbox.
- Automatic backup (`internal/backup`): ONLY into a folder the user chose (`backup.Folder(st)`, settings `backup_dir` + `backup_dir_bookmark`, same sandbox bookmark flow as the export folder via
  `internal/folderset`); no folder = no backup. `Backuper.Run` makes one copy a day (`VACUUM INTO` a `.tmp`, then rename) as `zygos-YYYY-MM-DD.db`, keeps the newest 7 and touches only files with that exact
  name pattern; nothing is written while the database is empty; choosing the folder makes the first copy at once. Restoring = quit the app and replace `scale.db`.
- Measurement context: a closed list of tags (`store.Tags`: after_workout, after_meal, evening, clothed, with_object, illness, holiday; `NormalizeTags` validates, dedupes, orders) plus the note,
  stored in `measurements.tags` (comma separated). Tags and note are the only editable parts of a stored measurement (`Store.SetMeasurementContext`, `API.SetMeasurementContext`; the update trigger bumps
  `data_rev`, so the export follows). Import: `tags` array / CSV column `tags` (separated by `|`), unknown tag = rejected entry. Export: columns `Tags` and `Note` (formatVersion 3). To add a tag:
  the list in `store/tags.go`, the schema enum in `importer/schema.go` (+ `docs/schema` and `llms-full.txt`), `tag.<id>` in both catalogs, the row in `exporter/agents.go`.
- Look settings (`api/ui.go`, in `Bootstrap` and `Settings`): `theme` auto|light|dark (CSS keys off `data-theme` on `<html>`; auto = no attribute, follows the system) and `show_empty` (default OFF: the overview hides
  charts without data and values that cannot be computed). The settings view fires the `zygos:ui` window event; `app.js` applies it and redraws. The warn colour is orange (`--warn`), not yellow.
- Export also writes `INDEX.md` (`exporter/index.go`): one row per person with the last measurement and the count, nothing that depends on the clock; rewritten only when its bytes change.

## MCP notes (step 9)
- `zygos mcp [--data-dir d]` serves MCP over stdin/stdout (`internal/mcpserver`, official go-sdk). Exactly four tools: `get_import_format`, `list_persons`,
  `get_measurements` (read-only; corrected weights + derived metrics, newest first, filters from/to/limit) and `import_data` (`payload` = the import
  format, `dry_run` REQUIRED). It is additive by design: no tool edits or deletes, and a test fails if a tool name suggests it. Tool input is validated
  against the schema (`import_data` embeds `importer.Schema()`), so the importer's schema is the single contract.
- Never write anything but protocol messages to stdout in this mode (logging goes to stderr). The server handles requests concurrently; clients wait for
  responses (do not pipeline dependent calls).
- The GUI import view shows the ready-to-paste `mcpServers` JSON (`API.McpConfig`, command = the running executable + `mcp`). With the Homebrew cask the
  stable command will be the linked `zygos`; update `McpConfig` when the cask exists.

## Scale pipeline notes (step 10)
- Flow: scanner (`ble.Run`) -> `pipeline.Handle` (queues, never blocks the Bluetooth callback) -> worker (`pipeline.Run`): `device.Registry.Identify` + driver `Decode` ->
  `store.TouchDevice` (a new scale is registered `pending`, event `scale:found`) -> `session.Tracker` per scale -> finished weighing -> if the scale is `approved`:
  raw `weight_kg` stored (`source ble`, driver, protocol, raw hex, extras) -> `matcher.Assign` -> events `measurement:new` + `data:changed`; a pending scale only
  produces `scale:pending_weighing` (nothing stored); an ignored scale nothing. The GUI shows these as toasts.
- `session.Tracker` (pure, time from readings/`Tick`): stores when the scale flags the frame final, or after `Idle` seconds of silence if the weight was steady
  for `MinStable` readings; repeated frames of the stored weight are ignored for as long as the scale sends them and for `Cooldown` (15 s) after a pause;
  a weight > `NewWeighingKg` (0.5) different is another person at once. Per scale; defaults in `session.DefaultConfig`.
- **Drivers:** implement `device.Driver` (`Match` must accept only frames `Decode` can decode), register in `scaleDrivers()` (app.go) and the dev server.
  `internal/device/okok` is PROVISIONAL (see its package comment and SPEC.md step 10): C0 and V20 only, weight only, kg only; real C0 frames from public captures
  and from the owner's scale are the fixtures (`okok_test.go`), V20 frames are synthetic. Verified on the owner's scale (2026-12-02): C0 in 1/100 kg equals the display;
  bytes 4-5 are 0/6000 (no impedance, also barefoot; the OKOK app's fat % tracks BMI, so it is estimated, not measured), bytes 6-7 constant `0A 11` (not the displayed temperature). Silvercrest SPWD 180 I1 sends nothing (no Bluetooth).
- **Documentation rule:** README, website (`docs/`, devices section + status note) and CHANGELOG must always say that only OKOK C0 weight is verified and every other driver is untested/needs testing. When a driver gets verified on a real scale, update all of them (docs: `index.html`, `lang/en.js` and every other `lang/<code>.js` (cs, es, de, pt, fr, it, pl, nl), `llms-full.txt` together, `go test ./internal/docscheck`).
- **All drivers (2026-12-02):** registry in `internal/device/drivers` (`drivers.All()`, used by app, sniff, dev server; order matters: broadcast drivers first, `sigscale` last).
  Protocol facts and sources: `internal/device/PROTOCOLS.md` (openScale / ble-scale-sync are GPL-3: facts only, never code). Everything except OKOK C0 is PROVISIONAL (not tried on a real scale).
  - Broadcast: `okok`, `miscale` (Mi Body Composition Scale 2 0x181B + Mi Smart Scale 1/2 0x181D), `xiaomi` (S200/S400/S400 Pro, encrypted MiBeacon, AES-CCM in `ccm.go`, needs
    `bindkey` + `mac` entered per scale; `device.KeyedDriver`, Decode without them = `ErrNeedsConfig`; pairs the two S400 packets per address, so ONE instance per process).
  - Connected (GATT, `device.Connectable`): `qnscale` (Renpho/QN FFE0/FFF0 + Lefu "55 AA" 0x1A10; no JieLi AE00 auth, no scrambled resistance) and `sigscale` (SIG WSS/BCS/UDS:
    Beurer/Sanitas; registers ONE Zygos user on the scale, slot + consent code in the scale config, neutral profile, "take measurement"; the old Beurer/Sanitas 0xFFE0 protocol is the separate `beurerold` driver: BF700/710/800, RT-Libra, SBF70, Silvercrest SBF75; ONE Zygos user `ZYG` on the scale, measures it, stored measurements are not read; provisional, no checksum in the protocol).
  - GATT layer: `ble.GATT` / `ble.Connector` (`gatt_darwin.go` shares the scanner's CBCentralManager, `gatt_other.go` = tinygo, untried). Pipeline connects to an APPROVED connectable scale
    when it advertises (`Config.Connector`, backoff 20 s, session 90 s); final readings of a session go straight to storage (not through the broadcast tracker). Tests use `device/gatttest`.
  - Per-scale config: `devices.config` (JSON, migration 0004), `Store.SetDeviceConfig`, `API.SetScaleConfig` (only the driver's `ConfigFields`, validated), shown in the scales view; never exported.
- `internal/device/miscale` (Xiaomi Mi Body Composition Scale 2, service data 0x181B, 13 bytes, kg only) is PROVISIONAL, from public sources (package comment); fixtures are two
  published frames plus synthetic ones. Final = stabilized AND impedance flag; without impedance (shoes) the tracker stores the steady weight after `Idle`; load-removed frames
  decode as 0 kg. Unknown flag bits (0x40, 0x01, ...) and pounds are refused. Newer Xiaomi scales (S200, S400) use encrypted MiBeacon (0xFE95, bindkey) and are NOT supported.
- **When the scale is at hand (step 12):** `build/bin/Zygos.app/Contents/MacOS/Zygos sniff --min-rssi -70 --seconds 90 > ~/Desktop/zygos-capture.txt` (scale next to the Mac; `--name`, `--all`, `--repeat` exist) from Terminal.app (not from an agent shell: the
  Bluetooth permission is attributed to the responsible process), step on the scale a few times with and without shoes, keep the output; the line shows the raw hex
  and, if recognised, `=> okok [...] kg final=... extra=...`. Add the real frames to `okok_test.go`, check weights against the display, see whether any bytes
  change with impedance (bytes 4-5 are constant on known units), and decide about impedance (encrypted frames / GATT) before trusting body composition.
- The dev server simulates an OKOK scale (address `SIM-SCALE`) stepping on every 25 s: approve it under Scales & calibration to see stored measurements, matching and toasts.

## Web server notes
- Optional, OFF by default (`internal/webserver`, settings `web_enabled`/`web_port`/`web_allow`, `API.WebServer`/`SetWebServer`, `api.StartWebServer` at startup; the Settings card; entitlement `network.server`).
  It listens on `:port` and `filterListener` closes connections from outside the allowed ranges (default: loopback + private networks) before any HTTP. The user chose NO password and full control, so
  the handler defends against browsers instead: RPC needs POST + header `X-Zygos-Web: 1` (the page's shim adds it), `Origin` must equal `Host`, and `Host` must be an IP, `localhost`, a single-label or a local-suffix name (DNS rebinding).
- The browser gets the frontend with `shim.js` injected: `window.go.api.API.*` over `POST /_zygos/rpc/<Method>`, events over SSE `/_zygos/events` (`host.Emit` -> `web.Publish`), `window.__zygosWeb = true`.
  `api.WebBlocked` lists methods refused there (native dialogs of the host, the web server's own settings, login item); the frontend hides those controls when `__zygosWeb` is set (no "Open file" in the import view: paste text).
  Read-only is the DEFAULT (setting `web_readonly`, `Settings.ReadOnly`): the handler refuses `api.WebWrite` methods (`read_only: ...`, 403) and the shim sets `window.__zygosReadOnly`, which `readOnly()` in `state.js` reads to hide add/edit/delete
  controls, the Import and Scales views and the matcher setting. `TestEveryMethodIsClassifiedForTheWeb` fails when a new `API` method is in none of `WebBlocked`, `WebWrite` or its read list: classify every new method (display preferences are reads).
  The Settings card has no Save button: every control calls `SetWebServer(enabled, port, allow, readOnly)` on change.
  `cmd/zygos-dev` uses the same handler (`Desktop: true`: no `__zygosWeb`) and can also start the real server from its Settings card on another port.
- NOT verified: listening inside the signed sandboxed .app (needs the `network.server` entitlement, macOS may ask about incoming connections / local network).

## Release and website notes (step 11)
- `make dist-mac` builds both archives (`Zygos-macOS-arm64.zip`, `Zygos-macOS-x64.zip`, made with `ditto` so the signature survives), `checksums.txt` and the Homebrew cask
  `build/dist/zygos.rb` (generated by `scripts/gen_cask.sh`; uses `postflight_steps`, links the CLI as `zygos`, `zap` removes the sandbox container). Verified: both
  archives unzip with a valid signature, arm64 / x86_64 as named. `brew style` is clean apart from the Sorbet/frozen-string sigils that only apply inside a tap.
- Release flow (like OmniDB): `make release VERSION=X.Y.Z` does it all: `make check`, `prepare-release` (VERSION, CHANGELOG roll, wails.json; commits and pushes), then `scripts/release.sh`
  (guards, builds, tags, pushes the tag, `gh release create`, puts the cask into the tap through the GitHub API, so a stale tap clone cannot break it). It publishes at once, there is no dry run.
  Publishing is outward-facing and is never run by an agent without the owner asking. The release also builds and uploads the Windows zips (`make dist-windows`, cross-compiled by Wails, unsigned) and the Linux tar.gz (`make dist-linux` -> `scripts/build_linux.sh`: Docker, `build/linux/Dockerfile`, tag `webkit2_41`, needs a running Docker daemon; amd64 runs emulated on Apple Silicon). `make dist` = everything + one `checksums.txt` + the cask. These builds are NOT tried on real hardware. winget: `make dist-windows-installer` (`scripts/build_windows_installer.sh`: Wails builds both exes, `makensis` runs in Docker, one `Zygos-windows-setup.exe` with x64+arm64; `build/windows/installer/project.nsi` is committed, `wails_tools.nsh` is generated) and `scripts/gen_winget_manifest.sh` (package `heptau.Zygos`, fork `heptau/winget-pkgs`); `release.sh` opens the version-bump PR only when `manifests/h/heptau/Zygos` already exists upstream, the FIRST version is submitted by hand (state: not yet submitted, the website and README do not mention winget until it is accepted). The website carries no version number (it links to `/releases/latest`), so a release needs no docs change.
- The website is ONE static page in `docs/` (same pattern as the owner's pg_atropos / pg_dbml sites): `index.html` + `style.css` + `script.js` + `lang/<code>.js`,
  served by GitHub Pages from `docs/` on zygos.80.cz (`docs/CNAME`; DNS `CNAME zygos -> heptau.github.io` and "Enforce HTTPS" are the owner's to set). Header: sponsor heart
  (github.com/sponsors/heptau), GitHub star, language menu (Auto + languages), theme menu (auto/light/dark); footer: author (80.cz), MIT, GitHub.
- **Language is automatic:** the inline script in `<head>` and `script.js` take the stored choice (`zygos_lang`), else the first of `navigator.languages` that has a dictionary, else
  English. Elements carry `data-t="key"` (also `data-t-title`, `data-t-alt`); their default content in `index.html` IS the English text (works without JS, for crawlers), `lang/en.js`
  repeats it so a switch back to English works. Screenshots follow the language and theme (`assets/img/<shot>[-dark]-<lang>.webp`, other languages get `en`). A language without a
  dictionary falls back to English automatically. **To add a language:** `lang/<code>.js` (same keys), a `<script>` tag, an entry in the menu, the code in the inline script list in `<head>`,
  and screenshots for it (or let it use English ones). `go test ./internal/docscheck` checks that the dictionaries have the same keys, that `index.html` equals `lang/en.js`, links/anchors,
  the menus, screenshots, sitemap, that `docs/schema/import-v1.json` equals `importer.Schema()` (regenerate with `zygos import --schema > docs/schema/import-v1.json`) and that the
  numbers quoted in `docs.match_text` match the code defaults.
- **Typography:** `make typolima` (needs Typolima 1.4.0 or newer: `brew install heptau/tap/typolima`; `make typolima ARGS=--check` only reports) runs Typolima over the website texts: non-breaking spaces after short words, curly quotes, dashes. Typolima understands JavaScript since 1.4.0 (it polishes only the values of object properties, never keys or code), so `scripts/typolima.py` runs it directly on `docs/lang/<code>.js` with the language of the file name (NBSP is written as `\u00a0`); the English defaults of `index.html` are then copied from `lang/en.js` (docscheck needs both equal). Run it after editing website texts; it is idempotent. Not part of `make check`.
- Screenshots in `docs/assets/img` (PNG from the capture, converted to WebP with `cwebp`) come from `go run ./cmd/zygos-dev --seed --no-sim` opened in headless Chrome with `?static` (the dev shim then skips the event stream, which would
  keep headless Chrome waiting): `--blink-settings=preferredColorScheme=1` is LIGHT and `0` is DARK, `--lang=<locale> --accept-lang=<locale>` (cs-CZ, en-US) picks the language, only cs and en have their own screenshots (es, de, pt, fr, it, pl, nl use the English ones); sizes 1280x1180 (overview), 1280x640, 1280x820.
