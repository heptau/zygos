# Changelog

All notable changes to Zygos are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/).

## [Unreleased]

### Added
- Windows installer `Zygos-windows-setup.exe` (NSIS, x64 and arm64 in one file, unsigned) in every release, and the winget manifests for it (`scripts/gen_winget_manifest.sh`, package id `heptau.Zygos`). `make release` opens the winget-pkgs version-bump PR once the package exists there; the first version has to be submitted by hand.

## [0.4.0] - 2026-12-07

### Added
- The table of measurements can be filtered (period, context, assignment) and is paged (50 rows); several measurements can be ticked and assigned, given a context or deleted at once.
- "Export CSV" in the overview of a person saves all their measurements (corrected weight, computed metrics) as a CSV file.

### Changed
- The measurements table is narrower: columns without any value (no impedance, no body composition) are left out unless empty items are shown, headers wrap, and in a narrow window every measurement is a small card. The table grows with the page instead of having its own scrollbar.
- In the narrow menu the people are shown by their initials, in grey under the icons.
- Changes of a measurement (context, new weighing, assignment) show up on the page at once without a blank flash and without losing the scroll position; a new weighing is also shown while the weighing dialog is open.
- The unassigned queue uses one compact line per measurement.

## [0.3.0] - 2026-12-05

### Added
- Windows (x64, arm64) and Linux (x64, arm64) builds are published with each release as `Zygos-windows-*.zip` and `Zygos-linux-*.tar.gz`, next to the macOS archives and one `checksums.txt`. They are new and not yet tried on real hardware.

### Changed
- The app is translated into Spanish, German, Portuguese, French, Italian, Polish and Dutch (next to English and Czech); the language follows the system or can be chosen in Settings. The translations are new, native review is welcome. Decimal commas are used in notifications for every language except English.
- The website is also translated into Spanish, German, Portuguese, French, Italian, Polish and Dutch (they show the English screenshots).
- The website texts get proper typography (non-breaking spaces, curly quotes) from Typolima; `make typolima` re-applies it after editing them.
- The website no longer names the current version and links to the latest release instead.

## [0.2.0] - 2026-12-04

### Added
- Optional web server (Settings, off by default): shows the window in a web browser, also on other devices on your network. You choose the port and the address ranges that may connect (default: this computer and the private networks). Every setting applies as soon as you change it (no Save button). There is no password. By default browsers are read-only: the page hides everything that adds, changes or deletes and the server refuses such requests; "Full control" lets anybody in an allowed range change and delete all data. Folder pickers, the web server settings and file dialogs stay at the computer. Requests from other web sites and from public host names are refused. Not yet tried inside the signed, sandboxed app.
- The weight, BMI, body fat and muscle charts can be moved through time (drag, ctrl + scroll to zoom, a strip with the whole history) and the period is chosen in a list (30 days to 5 years, All, or a custom span). The line is either the joined measurements or a moving average (7 days to 3 months).

### Changed
- The app is translated into Spanish, German, Portuguese, French, Italian, Polish and Dutch (next to English and Czech); the language follows the system or can be chosen in Settings. The translations are new, native review is welcome. Decimal commas are used in notifications for every language except English.
- Charts are always one per row at full width (the chart size switch is gone). The height chart runs from birth to today. Every chart has about twice as many gridlines on the vertical axis. The chart type, the period and the from/to dates sit in one row above the charts.
- The app now has the sandbox permission `network.server` (needed only by the optional web server, which is off by default). Zygos still opens no outgoing connections.

### Fixed
- Beurer/Sanitas (SIG) scales: a stored user slot or consent code outside the range the protocol allows is treated as "not registered" instead of being silently truncated.

## [0.1.0] - 2026-12-03

### Added
- First public version. A local app for macOS (sandboxed, signed) that listens to Bluetooth Low Energy broadcasts of smart scales and keeps your measurements on your computer. No account, no cloud, no telemetry.
- Raw measurements only in a local SQLite database; BMI, body composition, BMR and the ideal weight are always calculated on the fly from the raw data, the person's profile and the (interpolated) height.
- Several people in a household: automatic assignment by weight history, a queue for measurements nobody could be assigned to, one-click correction of an assignment.
- Several scales with per-scale calibration (offset and scale factor) applied at runtime; calibration from a known weight; new scales wait for your approval.
- The menu bar icon can be switched off in Settings.
- Menu bar item with the number of measurements waiting for an owner, system notifications about new measurements and unrecognised weighings, and an optional start at login (macOS).
- Height-for-age percentile (WHO, measured heights of children and teenagers) in the overview and the export, and the usual range of height for the age and sex (WHO 3rd-97th percentile) with an "in / below / above the usual range" tag on the overview card, a band in the height chart and a line in the export.
- Dashed line of the typical weight and BMI for the age and sex (WHO reference for children, BMI 22 for adults) with a shaded usual range (5th-95th percentile; BMI 18.5-25 for adults) in the weight and BMI charts.
- Import of the history export of the OKOK app (.xlsx): date, time and weight; GUI file dialog, `zygos import --format okok` (auto-detected).
- Tags and a note on measurements (after workout, after a meal, evening, clothed, carrying something, ill, holiday): edited in the overview and the queue, importable, shown to AI agents in the export.
- Automatic daily backup of the database into a folder you choose (the newest 7 copies are kept); without a folder nothing is backed up.
- Settings: light, dark or automatic theme; an option to show items that have no data (hidden by default); orange instead of yellow for warnings.
- `INDEX.md` in the export folder: every person with the time of the last measurement, so an agent sees at a glance who was weighed lately.
- Height history with estimates between records and for children (recognised from the date of birth), based on the WHO growth references; BMI-for-age percentile for children 5-19 years.
- More scale drivers, all provisional until tried on real scales: Xiaomi Mi Smart Scale 1/2; Xiaomi S200 / S400 / S400 Pro (encrypted broadcasts: enter the bindkey and MAC address of the scale under Scales & calibration); scales Zygos connects to over Bluetooth: Renpho / QN / Lefu and Bluetooth-standard scales (Beurer, Sanitas).
- Driver for the older Beurer / Sanitas scales (BF 700 / 710 / 800, Sanitas SBF 70, Silvercrest SBF 75): Zygos connects, registers its own user on the scale and takes the weight and impedance. Provisional until tried on a real scale.
- Driver for the Xiaomi Mi Body Composition Scale 2 (XMTZC05HM, "MIBFS"): weight and impedance from its unencrypted broadcast (service data 0x181B), so body composition is computed when you stand on it barefoot. Provisional until tried on a real scale.
- Charts of weight, BMI, body fat, muscle and height (with the WHO median curve), light and dark theme, Czech and English interface.
- Import of older data from any source (JSON or CSV; `zygos import`), manual entry, and an MCP server (`zygos mcp`) so that an AI agent can convert and import data for you; import only ever adds.
- Optional Markdown export for AI agents: one file per person in a folder you choose, rewritten only for the people whose data changed.
- Drivers for OKOK / Chipsea broadcast scales (families C0 and V20, weight only). **Provisional**: based on public reverse-engineering, not yet verified on a real scale.
- Diagnostics view and `zygos sniff` to capture the packets of a scale that is not recognised yet.
