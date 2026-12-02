# Zygos – lokální monitor chytrých vah (BLE) s GUI a exportem pro AI agenty

> Revidovaná specifikace a plán implementace. Změny oproti původnímu zadání jsou shrnuty v kapitole 10.

## 1. Cíl projektu

Samostatná desktopová aplikace v **Go** (macOS – primárně a v App Sandboxu, dále Linux a Windows), která:

1. Po spuštění nepřetržitě naslouchá BLE komunikaci **schválených** chytrých vah. Podpora vah je řešena přes **ovladače (drivery)** – první je OKOK·International (Chipsea), další (standardní BLE Weight Scale / Body Composition Service, Xiaomi, …) lze doplnit bez zásahu do zbytku aplikace.
2. Ukládá **pouze surová naměřená data** (váha, impedance, případně tep) do lokální SQLite databáze (single source of truth).
3. Automaticky rozpoznává váženou osobu podle historie hmotnosti; nerozpoznaná měření čekají ve frontě na ruční přiřazení, každé přiřazení lze zpětně opravit.
4. Odvozené metriky (BMI, tuk, svaly, voda, BMR, …) počítá **vždy za běhu** ze surových dat, profilu osoby a (interpolované) výšky. Vzorce jsou verzované.
5. **Volitelně** (pokud je v nastavení zvolena složka) udržuje pro každou osobu aktuální Markdown soubor `<složka>/<slug>.md` jako kontext pro AI agenty – přegeneruje se jen soubor osoby, které se změna týká. Export je **vždy anglicky**.
6. Poskytuje GUI (Wails, nativní WebView) v **češtině a angličtině** (další jazyky snadno doplnitelné): grafy po osobách, fronta nepřiřazených měření, profily a historie výšky, ruční zadání a import starších měření, správa zařízení, nastavení, diagnostika.
7. Nabízí **importní API** pro starší data z libovolného zdroje: jednotný JSON/CSV formát, CLI (`zygos import`) a **MCP server** (`zygos mcp`), přes který může data naimportovat AI agent.

Aplikace je čistě lokální – žádná síťová komunikace, žádná telemetrie. Jde o zdravotní data.

---

## 2. Technologický stack a omezení

| Oblast | Volba | Poznámka |
|---|---|---|
| Jazyk | Go (poslední stabilní) | |
| GUI | **Wails v2** + vanilla JS/HTML/CSS | Stejně jako OmniDB (v2.17.x) – ověřený sandbox, podepisování, entitlements. Komunikace frontend↔Go přes Wails bindings a eventy, **bez lokálního HTTP serveru** (není potřeba entitlement `network.server`). |
| Grafy | vlastní SVG graf (`frontend/js/charts.js`) | Bez závislosti, 100 % offline, téma světlý/tmavý přes CSS, čárkovaná reference a rozlišení změřeno/odhad. (Původně plánovaný uPlot by vyžadoval stažení knihovny.) |
| Databáze | `modernc.org/sqlite` | Čisté Go, WAL režim. |
| BLE | `tinygo.org/x/bluetooth` | macOS: CoreBluetooth, Linux: BlueZ (D-Bus), Windows: WinRT. |
| i18n | vlastní `internal/i18n` (JSON katalogy přes `embed`) | cs + en, nastavení „Automaticky“ podle jazyka OS. Nový jazyk = nový JSON soubor. |
| MCP | `github.com/modelcontextprotocol/go-sdk` (stdio) | Oficiální Go SDK; jen lokální stdio, žádná síť. |
| Build | `Makefile` (vzor OmniDB) | macOS `.app` podepsaná vlastním (self-signed) certifikátem, aby se sandbox skutečně uplatnil. |
| Distribuce | GitHub Releases + Homebrew cask v `heptau/homebrew-tap` | Jako OmniDB. Winget a další kanály později – Windows build ale udržujeme kompilovatelný od začátku. |
| Identita | repozitář `github.com/heptau/zygos` (= Go modul), bundle ID `cz.80.zygos`, licence **MIT** | |
| Web | statické HTML v `docs/` → GitHub Pages | Vzor `omnidb/docs`, viz kapitola 6I. |

**Upřesnění „bez CGO“:** Wails na macOS/Linuxu i CoreBluetooth binding (`cbgo`) CGO používají – nelze se mu vyhnout. Požadavek proto zní: *žádné externí runtime ani knihovny, které by uživatel musel instalovat* (Python, Node.js, …). Výsledkem je na macOS jedna `.app`, na Windows jedno `.exe`, na Linuxu jedna binárka (závislá jen na systémovém WebKitGTK, jako každá Wails aplikace). Vlastní kód (store, metriky, matcher, drivery) zůstává čisté Go a je testovatelný bez GUI i bez Bluetooth.

**Kvalita kódu:** modulární struktura, důsledné ošetření chyb, žádné ORM, žádné zbytečné abstrakce. Jediná „velká“ abstrakce je rozhraní driveru zařízení – ta je zde smyslem projektu.

---

## 3. Struktura projektu

```
zygos/
├── main.go                  # vstup: bez argumentů GUI (wails.Run), jinak podpříkazy
│                            #   sniff | import | persons | mcp  (+ globální --data-dir)
├── app.go                   # Wails bindings (metody volané z frontendu) + eventy
├── internal/
│   ├── i18n/                # katalogy locales/{cs,en}.json, T()/Tn(), výběr jazyka
│   ├── importer/            # jednotný importní formát, validace, deduplikace, dry-run
│   ├── mcpserver/           # MCP nástroje nad importerem a storem (stdio)
│   ├── device/              # rozhraní Driver, typ Reading, registr driverů
│   │   ├── okok/            # OKOK / Chipsea (broadcast v1/v2, …)
│   │   └── blewss/          # (fáze 2) standardní GATT 0x181D / 0x181B
│   ├── ble/                 # skener, stav adaptéru, automatická obnova, předávání paketů driverům
│   ├── session/             # stabilizace a debouncing → jedno finální měření za vážení
│   ├── store/               # SQLite: migrace, CRUD, transakce
│   ├── matcher/             # rozpoznání osoby
│   ├── metrics/             # interpolace výšky + BIA vzorce (verzované)
│   ├── exporter/            # Markdown export pro AI agenty
│   └── platform/            # datový adresář, security-scoped bookmarks (darwin), spouštění po přihlášení
├── frontend/                # index.html, js/, css/, vendor/uplot/
├── build/darwin/            # Info.plist, entitlements.plist, PrivacyInfo.xcprivacy
├── docs/                    # web projektu pro GitHub Pages (statické HTML, cs + en)
├── scripts/                 # release, generování Homebrew casku
├── Makefile
├── AGENTS.md                # kontext projektu pro AI (vývoj)
├── CHANGELOG.md
├── LICENSE                  # MIT
├── VERSION
└── README.md
```

---

## 4. Umístění dat a macOS sandbox

- **Databáze** leží v datovém adresáři aplikace, ne v relativní cestě `data/`:
  - macOS: `~/Library/Application Support/Zygos/` (v sandboxu automaticky uvnitř kontejneru `~/Library/Containers/cz.80.zygos/…`),
  - Linux: `$XDG_CONFIG_HOME/zygos/` (resp. `$XDG_DATA_HOME`), Windows: `%AppData%\Zygos\`.
  - Přepsatelné flagem `--data-dir` (vývoj, testy).
- **Složka pro Markdown exporty** se vybírá nativním dialogem. V sandboxu se k ní vytvoří **security-scoped bookmark** (uložený v DB v tabulce `settings`), aby přístup přetrval restart – stejně jako u `.pgpass` / VCS složky v OmniDB. Pokud bookmark přestane platit (složka smazána/přesunuta), aplikace export pozastaví a v GUI vyzve k novému výběru.
- **Entitlements** (`build/darwin/entitlements.plist`):
  - `com.apple.security.app-sandbox`
  - `com.apple.security.device.bluetooth` – nutné pro CoreBluetooth v sandboxu
  - `com.apple.security.files.user-selected.read-write` – výběr složky exportu, ukládání záloh/diagnostiky
  - `com.apple.security.files.bookmarks.app-scope` – trvalý přístup k vybrané složce
  - `com.apple.security.cs.allow-jit` – jinak WKWebView zůstane prázdné (zkušenost z OmniDB)
  - `com.apple.security.network.client` – **vyžaduje WKWebView** (bez něj WebKit procesy spadnou a okno zůstane prázdné; ověřeno). Aplikace sama žádná spojení nenavazuje; `network.server` není potřeba (žádný lokální HTTP server).
- **CLI a MCP v sandboxu:** podpříkazy spouští stejnou podepsanou binárku z `.app` (Homebrew cask ji nalinkuje jako `zygos` do PATH). Sandboxovaný proces dostane stejný kontejner (podle bundle ID), takže pracuje se stejnou databází jako GUI. Libovolné cesty k souborům ale číst nesmí → CLI import čte **stdin**, MCP dostává data přímo v parametrech nástroje. (Ověřit ve spike.)
- **Souběh procesů:** GUI, CLI i MCP mohou běžet současně nad jednou DB – WAL + `busy_timeout`. GUI pozná změnu z jiného procesu přes `PRAGMA data_version` (kontrola každé ~2 s) a obnoví zobrazení i exporty.
- **Info.plist:** `NSBluetoothAlwaysUsageDescription` (text žádosti o oprávnění), `LSApplicationCategoryType = public.app-category.healthcare-fitness`, `ITSAppUsesNonExemptEncryption = NO`.
- **Podepisování:** jako OmniDB – self-signed certifikát vytvořený Makefilem (ad-hoc podpis `-` sandbox reálně nezapne), `--options runtime`, přepsatelné přes `MAC_SIGN_IDENTITY`.

---

## 5. Databázové schéma (SQLite)

Databáze ukládá **výhradně surová data, profily a konfiguraci**, nikdy vypočtené metriky. Všechny časy měření jsou v **UTC (RFC 3339, pevná šířka s milisekundami, aby šlo řadit jako text)**, data (výška, narození) jako `YYYY-MM-DD`. Zobrazení v lokálním čase řeší GUI/exporter.

```sql
PRAGMA foreign_keys = ON;
PRAGMA journal_mode = WAL;

CREATE TABLE schema_migrations (
    version    INTEGER PRIMARY KEY,
    applied_at TEXT NOT NULL
);

CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value BLOB                                  -- např. export_dir, export_dir_bookmark, language, …
);

CREATE TABLE persons (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    slug         TEXT NOT NULL UNIQUE CHECK (slug GLOB '[a-z0-9]*' AND slug NOT GLOB '*[^a-z0-9-]*'),
    name         TEXT NOT NULL,
    sex          TEXT NOT NULL CHECK (sex IN ('M', 'F')),
    birth_date   TEXT NOT NULL,                 -- YYYY-MM-DD
    tolerance_kg REAL NOT NULL DEFAULT 2.5 CHECK (tolerance_kg > 0),
    data_rev     INTEGER NOT NULL DEFAULT 0,    -- zvyšují triggery při každé změně dat osoby (pro exporter)
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
);

CREATE TABLE height_logs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    person_id   INTEGER NOT NULL REFERENCES persons(id) ON DELETE CASCADE,
    measured_at TEXT NOT NULL,                  -- YYYY-MM-DD
    height_cm   REAL NOT NULL CHECK (height_cm BETWEEN 30 AND 260),
    UNIQUE (person_id, measured_at)
);

-- Zařízení, která aplikace zaznamenala. Měření se ukládají jen ze schválených.
CREATE TABLE devices (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    driver        TEXT NOT NULL,                -- 'okok', 'ble-wss', …
    address       TEXT NOT NULL,                -- MAC (Linux/Windows) nebo CoreBluetooth UUID (macOS)
    model         TEXT,                         -- co driver z paketu/jména zjistil
    name          TEXT NOT NULL,                -- uživatelský název („Váha v koupelně“)
    status        TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'ignored')),
    weight_offset_kg    REAL NOT NULL DEFAULT 0.0 CHECK (weight_offset_kg BETWEEN -20 AND 20),   -- kalibrace váhy
    weight_scale_factor REAL NOT NULL DEFAULT 1.0 CHECK (weight_scale_factor BETWEEN 0.5 AND 1.5),
    first_seen_at TEXT NOT NULL,
    last_seen_at  TEXT NOT NULL,
    UNIQUE (driver, address)
);

CREATE TABLE measurements (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    measured_at        TEXT NOT NULL,           -- UTC RFC 3339 (čas ustálení / čas ze zařízení)
    received_at        TEXT NOT NULL,           -- UTC RFC 3339 (kdy jsme záznam uložili)
    source             TEXT NOT NULL CHECK (source IN ('ble', 'manual', 'import')),
    device_id          INTEGER REFERENCES devices(id) ON DELETE RESTRICT,   -- NULL jen u manual/import; CHECK: source='ble' ⇒ device_id NOT NULL

    person_id          INTEGER REFERENCES persons(id) ON DELETE SET NULL,
    assignment_status  TEXT NOT NULL DEFAULT 'unassigned'
                       CHECK (assignment_status IN ('auto', 'manual', 'unassigned', 'ignored')),
    assigned_at        TEXT,

    -- surová data (NULL = zařízení veličinu neposlalo); vždy normalizováno na kg / Ω / bpm
    weight_kg          REAL NOT NULL CHECK (weight_kg > 0),
    impedance_ohm      INTEGER,
    impedance_high_ohm INTEGER,
    heart_rate_bpm     INTEGER,
    extra_json         TEXT,                    -- další veličiny, které driver umí a nemají sloupec

    -- audit přenosu
    driver             TEXT,
    protocol_version   TEXT,
    raw_payload        TEXT,                    -- hex; NULL u ručního zadání / importu

    -- ruční zadání a import
    note               TEXT,                    -- volná poznámka (např. „ráno, nalačno“, zdroj importu)
    import_ref         TEXT UNIQUE,             -- idempotentní klíč importu (opakovaný import nevytvoří duplicitu)

    CHECK ((person_id IS NULL) = (assignment_status IN ('unassigned', 'ignored')))
);

CREATE INDEX idx_measurements_person_time ON measurements (person_id, measured_at);
CREATE INDEX idx_measurements_status      ON measurements (assignment_status);
```

- Triggery na `measurements` (insert/update/delete – u změny osoby pro starou i novou) a `height_logs` zvyšují `persons.data_rev`; změna profilu ho zvyšuje v aplikačním kódu. Díky tomu exporter pozná, co se změnilo, **i když změnu provedl jiný proces** (CLI, MCP).
- Migrace jsou číslované SQL soubory zabudované přes `embed`, aplikované v transakci při startu.

---

## 6. Požadavky na moduly

### A. Zařízení a drivery (`internal/device`)

```go
type Reading struct {
    At              time.Time       // čas ze zařízení, jinak čas příjmu
    WeightKg        float64
    ImpedanceOhm    *int
    ImpedanceHighOhm *int
    HeartRateBPM    *int
    Stable          bool            // zařízení hlásí ustálenou hodnotu
    Final           bool            // zařízení hlásí konec měření (např. dopočítaná impedance)
    Extra           map[string]any
    ProtocolVersion string
    Raw             []byte
}

type Advertisement struct {
    Address          string
    LocalName        string
    RSSI             int
    ManufacturerData map[uint16][]byte
    ServiceData      map[string][]byte
    ServiceUUIDs     []string
}

type Driver interface {
    ID() string                                   // 'okok'
    Match(adv Advertisement) (model string, ok bool)
    Decode(adv Advertisement) (*Reading, error)    // driver založený na broadcastu
}

// Volitelné rozšíření pro zařízení, ke kterým je nutné se připojit (GATT).
type ConnectingDriver interface {
    Driver
    Session(ctx context.Context, dev ble.Connection, out chan<- Reading) error
}
```

- Registr driverů; každý driver ve vlastním podbalíčku s testy dekodéru na **reálných hex paketech**.
- **OKOK driver (fáze 1):** varianty OKOK Broadcast v1/v2 a Yoda0/Yoda1 z Manufacturer Specific Data; rozpoznání jednotky (kg/lb/st/jin) a desetinných míst z příznaků a normalizace na kg. Referenční zdroje: openScale (BluetoothOKOK*), komunitní dekodéry (ESPHome / Home Assistant). **Pozor na licence** – openScale je GPLv3, proto přebíráme pouze popis protokolu, ne kód. Konkrétní bajtové rozložení se ověří sniffem na váze uživatele.
- **Standardní BLE Weight Scale (0x181D) / Body Composition (0x181B)** – fáze 2, přes `ConnectingDriver`. Tím se pokryje velká část vah od dalších výrobců.

### B. BLE skener (`internal/ble`) a stabilizace (`internal/session`)

- Skener předává každou reklamu registru driverů. Neznámá zařízení ignoruje (v diagnostice je lze zobrazit).
- **Schvalování zařízení:** první paket od nového zařízení, které některý driver rozpozná, vytvoří záznam v `devices` se stavem `pending` a GUI ho nabídne ke schválení. Měření se ukládají jen ze `approved`. Chrání to před ukládáním vážení sousedů (BLE broadcast dosáhne přes zeď) a umožňuje více vah v domácnosti.
- **Stabilizace (session):** pro každé zařízení běží stavový automat jednoho vážení:
  - vážení začíná prvním paketem s nenulovou hmotností,
  - finální měření = poslední ustálený (`Stable`) paket; pokud driver hlásí `Final` (např. po dopočtu impedance), uloží se ihned,
  - vážení končí, když přijde `Final`, nebo po **N s bez paketu** (výchozí 5 s), nebo když hmotnost klesne k nule,
  - po uložení se další pakety stejného zařízení ignorují **15 s**, pokud se hmotnost nezmění o více než 0,5 kg (= nové vážení).
  - Logika je čistá funkce nad proudem `Reading` s injektovaným časem → plně testovatelná bez BLE.
- **Odolnost:** vypnutý adaptér, chybějící oprávnění (macOS TCC) ani ztráta adaptéru aplikaci neshodí. Stav (`listening`, `adapter_off`, `unauthorized`, `error`) a čas posledního paketu se posílá do GUI eventem; skener se v intervalech (exponenciální backoff, max. 30 s) pokouší obnovit.
- **Diagnostika:**
  - CLI `zygos --sniff [--all]` – vypisuje surové hex pakety (adresa, RSSI, jméno, manufacturer/service data a výsledek dekódování driverem) do stdout. Primárně pro vývoj/nepodepsaný build; podepsanou sandboxovou `.app` lze spustit stejně (`Zygos.app/Contents/MacOS/zygos --sniff`).
  - Totéž v GUI: záložka **Diagnostika** s živým výpisem paketů (filtr na rozpoznaná / všechna zařízení) a tlačítkem „Uložit záznam…“ (nativní dialog) – pohodlné pro zachycení paketů nové váhy a doplnění testů.

### C. Rozpoznání osoby (`internal/matcher`)

Matcher je čistá funkce `Match(w float64, at time.Time, candidates []PersonHistory, cfg Config) Result`.

1. Pro každou osobu se spočítá **referenční hmotnost** `W_ref` = medián posledních až 3 přiřazených (`auto`/`manual`) měření z posledních 30 dnů; pokud žádné není, poslední přiřazené měření. Osoba bez jediného přiřazeného měření se automaticky nepáruje (první měření přiřadí uživatel).
2. `Δt` = počet dnů od posledního přiřazeného měření osoby.
3. Dynamická tolerance: `tol = tolerance_kg + min(Δt × 0.05, 2.0)`.
4. Kandidáti = osoby, kde `|W − W_ref| ≤ tol`, seřazení podle `|W − W_ref|`.
5. **Automatické přiřazení** (`auto`) jen pokud existuje právě jeden kandidát **a** zároveň rozdíl vzdálenosti nejbližší a druhé nejbližší osoby (i mimo toleranci) je ≥ `ambiguity_gap_kg` (výchozí 1,5 kg, nastavitelné). Jinak `unassigned`.
6. Výsledek obsahuje i zdůvodnění (kandidáti, vzdálenosti), které GUI zobrazí u nepřiřazeného měření jako nápovědu („nejspíš Jan, 0,8 kg“), a předvyplní ho.

Další pravidla:
- Ruční přiřazení / oprava nastaví `manual`, „Ignorovat“ nastaví `ignored` (záznam zůstává, jen se nikde nepočítá; lze vrátit). Smazání je samostatná, potvrzovaná akce.
- Po ručním přiřazení nebo založení nové osoby GUI nabídne „Zkusit znovu spárovat nepřiřazená“ – matcher proběhne nad frontou (nikdy nepřepisuje `manual` ani `ignored`).

### D. Výška a metriky (`internal/metrics`)

- **`HeightAt(person, logs, date)`**:
  - mezi dvěma záznamy lineární interpolace podle dnů,
  - před prvním záznamem první známá výška,
  - po posledním záznamu: dospělý → poslední výška; člověk mladší 19 let v době posledního záznamu (rostoucí se odvozuje jen z data narození, nezadává se) → extrapolace rychlosti růstu z posledních dvou záznamů (jen kladná rychlost, max. +2,0 cm od posledního záznamu),
  - bez záznamu výšky → `nil` (metriky závislé na výšce se nepočítají a GUI upozorní).
- **Metriky** (jen v paměti), každá jako `*float64` (`nil` = nelze spočítat):
  věk v den vážení, BMI, ideální váha, tělesný tuk (% a kg), LBM, svalová hmota (kg a %), voda (%), kostní hmota, bílkoviny (%), BMR; u dětí 5–19 let BMI z-skóre a percentil WHO.
  **Viscerální tuk a metabolický věk se nepočítají:** neexistují pro ně veřejné ověřené rovnice (výrobci vah používají vlastní, neveřejné), vymyšlená čísla by klamala. Lze doplnit, pokud se objeví zdroj.
  Použité rovnice: Sun 2003 (beztuková hmota z impedance, věk ≥ 12), Janssen 2000 (kosterní svalovina, dospělí), voda = 73,2 % beztukové hmoty, kost ≈ 5 % beztukové hmoty (hrubý odhad), bílkoviny = zbytek beztukové hmoty, BMR podle Mifflin–St Jeor (dospělí) / Schofield (< 18 let). Neplausibilní impedance (mimo 100–2000 Ω nebo tuk mimo 2–70 %) → složení těla `nil`.
- Bez impedance → jen BMI, ideální váha (a BMR podle Mifflin-St Jeor, který impedanci nepotřebuje).
- **Děti (věk < 18 let):** BIA vzorce pro dospělé jsou pro děti nespolehlivé a hodnocení BMI podle dospělých kategorií je chybné. Pro děti se počítá BMI + **BMI percentil / z-skóre podle WHO (LMS tabulky 5–19 let, zabudované)**; tělesné složení jen tam, kde má vzorec dětskou variantu, jinak `nil`.
- Vzorce (Deurenberg, Janssen, Kyle, Mifflin-St Jeor, …) jsou v samostatném souboru s konstantou `FormulaVersion` (např. `2026.1`) a unit testy s referenčními hodnotami. Výsledky se budou lišit od aplikace OKOK (výrobci používají vlastní, neveřejné rovnice) – to je očekávané a uvedeno v README i v exportu.

### E. Markdown export pro AI agenty (`internal/exporter`)

- **Zapnuto jen pokud je v nastavení vybrána složka exportu.** Bez ní se nic nezapisuje.
- Exporter si v `settings` pamatuje pro každou osobu naposledy exportovaný `data_rev`. Při změně dat (událost ze storu v rámci procesu, `PRAGMA data_version` při změně z CLI/MCP, start aplikace) porovná revize a přegeneruje **jen soubory osob, jejichž `data_rev` se změnil** – typicky jedna osoba, u opravy přiřazení obě dotčené. Změny se krátce (≈1 s) seskupí, takže hromadný import vyvolá jediný zápis na osobu.
- Exportuje jen GUI proces (vlastní bookmark ke složce); CLI/MCP export nedělají – doběhne, jakmile GUI změnu zaznamená nebo se příště spustí.
- Jazyk exportu je vždy angličtina (nezávisle na jazyku UI), formát data ISO 8601.
- Zápis atomicky: `<slug>.md.tmp` ve stejné složce + `os.Rename`.
- Změna slugu → smazání starého souboru; smazání osoby → smazání jejího souboru.
- Při startu: pokud se změnila `FormulaVersion` nebo složka exportu, přegenerují se všechny soubory (uloženo v `settings`). V nastavení je i tlačítko „Exportovat vše nyní“.
- Do složky se zapisuje i `AGENTS.md` – popis struktury složky, význam sloupců, jednotky, upozornění, že metriky jsou odhady.
- Výstup je **deterministický** (stejná data → stejný soubor, bajt po bajtu), aby šel verzovat gitem a agent viděl jen skutečné změny. Proto `last_updated` = čas posledního měření/změny dat, ne čas generování.
- Formát `<slug>.md`:
  - YAML frontmatter: `person`, `slug`, `sex`, `birth_date`, `current_height_cm`, `formula_version`, `last_updated`, `measurement_count`,
  - **Aktuální stav** – poslední měření s metrikami, trend za 30 a 90 dní (změna hmotnosti, tuku, svalů),
  - **Historie výšky** – tabulka,
  - **Historie měření** – tabulka od nejnovějšího: datum/čas (lokální, s časovou zónou), váha, impedance, tep, dopočtené metriky, `Zdroj` (`auto`/`manual`). Měření `ignored` se neexportují.

### F. Ruční zadání, import a API pro AI (`internal/importer`, `internal/mcpserver`)

Cíl: dostat do Zygos starší data z čehokoli (jiná aplikace, tabulka, poznámky, fotky displeje…). Zygos neumí každý zdroj – umí **jeden dobře popsaný formát**, do kterého data převede člověk nebo AI agent.

**Jádro – `importer`** (sdílené GUI, CLI i MCP):
- Vstup: seznam měření a záznamů výšky, volitelně nové osoby.
  ```json
  {
    "format": "zygos-import",
    "version": 1,
    "persons": [
      { "slug": "kuba", "name": "Kuba", "sex": "M", "birth_date": "2015-04-02" }
    ],
    "heights": [
      { "person": "kuba", "date": "2024-09-01", "height_cm": 132.5 }
    ],
    "measurements": [
      { "person": "kuba", "measured_at": "2024-09-01T07:30:00+02:00", "weight_kg": 28.4,
        "impedance_ohm": 612, "heart_rate_bpm": null, "note": "export z OKOK", "ref": "okok-2024-09-01-0730" }
    ]
  }
  ```
- CSV varianta pro jednu osobu s pevnou hlavičkou `measured_at,weight_kg,impedance_ohm,heart_rate_bpm,note` (snadné z tabulky).
- `persons` jsou volitelné: existující osoba se jen odkáže slugem, nová se založí jen pokud je v `persons` uvedena celá. Měření bez `person` → `unassigned` (zařadí se do fronty, matcher se na stará data **nespouští**).
- Validace každé položky (rozsahy hmotnosti/impedance/tepu/výšky, platné datum, čas bez časové zóny = lokální čas počítače – zdokumentováno). Chybné položky se odmítnou s přesným důvodem, ostatní projdou.
- **Deduplikace:** podle `ref` (→ `import_ref`), jinak podle shody osoba + čas (±1 min) + hmotnost (±0,05 kg). Opakovaný import téhož souboru nic nezduplikuje.
- **Dry-run:** vrátí, co by se stalo (nové / duplicitní / chybné, s důvody), bez zápisu. Skutečný import proběhne v jedné transakci.
- Výsledek importu: `source = 'import'`, s osobou `assignment_status = 'manual'`.
- **Přesná pravidla (implementováno):** import jen přidává, nikdy nepřepisuje. Existující osoba (slug) zůstane beze změny. Výška téhož dne se stejnou hodnotou je duplicita, s jinou hodnotou chyba. Měření je duplicita, pokud je stejný `ref`, nebo existuje měření do ±1 min a ±0,05 kg, které nepatří jiné osobě (nepřiřazené nebo bez uvedené osoby se počítá jako shoda). Neznámá pole v JSON jsou chyba. CSV: oddělovač čárka nebo středník (desetinná čárka), BOM, sloupce `measured_at, weight_kg, impedance_ohm, impedance_high_ohm, heart_rate_bpm, note, ref, person`. Dry-run proběhne jako skutečný import v transakci, která se vrátí zpět, takže hlásí i duplicity uvnitř jedné dávky. Kód ukončení CLI: 0 v pořádku, 1 selhání, 2 dokončeno, ale některé položky odmítnuty. Čas bez zóny = místní čas počítače.

**Vstupní body:**
1. **GUI – ruční zadání:** u osoby tlačítko „Přidat měření“ (datum, čas, váha, volitelně impedance, tep, poznámka) → `source = 'manual'`; podobně „Přidat výšku“.
2. **GUI – import:** vložit text (JSON/CSV) nebo otevřít soubor (nativní dialog), náhled s výsledkem dry-runu, potvrzení.
3. **CLI:**
   - `zygos import [--dry-run] [--format json|csv --person <slug>] < data.json` – čte stdin, výsledek vypíše jako JSON,
   - `zygos persons` – seznam osob (slug, jméno, počet měření, rozsah dat) jako JSON,
   - `zygos import --schema` – vypíše JSON Schema formátu (pro AI agenty).
4. **MCP server** – `zygos mcp` (stdio), registrace např. v Claude Code/Desktop jedním příkazem uvedeným v README a v Nastavení (tlačítko „Kopírovat konfiguraci MCP“). Nástroje:
   - `list_persons` – osoby a souhrn jejich dat,
   - `get_measurements(person, from?, to?)` – existující data (agent si ověří, co už v DB je),
   - `import_data(payload, dry_run)` – stejný formát jako výše; agent má nejdřív volat s `dry_run: true`,
   - `get_import_format` – popis formátu a pravidel (JSON Schema + příklady).
   MCP záměrně **neumí mazat ani přepisovat** existující měření – jen přidávat. Opravy a mazání zůstávají v GUI.

Proč ne lokální HTTP API: vyžadovalo by entitlement `network.server`, správu tokenu a otevřený port. CLI + MCP pokryjí skripty i AI agenty bez síťového přístupu.

### G. Lokalizace (`internal/i18n`)

- Katalogy `locales/cs.json`, `locales/en.json` (ploché klíče, `{name}` interpolace, plurály `one`/`few`/`other` – čeština potřebuje všechny tři).
- Frontend dostane katalog přes binding při startu; statické HTML používá atributy `data-i18n`, `data-i18n-title`, `data-i18n-placeholder`.
- Nastavení jazyka: Automaticky (podle OS) / Čeština / English; změna se projeví okamžitě (překreslení UI).
- **Test hlídá úplnost:** všechny katalogy musí mít stejné klíče a stejné interpolační proměnné – chybějící překlad selže v testu, ne potichu v UI.
- Lokalizované formáty čísel a dat v UI (`Intl`). CLI, MCP a export jsou vždy anglicky.

### I. Web projektu (`docs/` → GitHub Pages)

- **Jedna statická stránka** podle vzoru webů `pg_atropos` / `pg_dbml`, publikovaná z `docs/` na **`https://zygos.80.cz/`** (`docs/CNAME`; DNS `CNAME zygos → heptau.github.io`, „Enforce HTTPS“).
- **Záhlaví:** srdíčko (podpora, `github.com/sponsors/heptau`), hvězdička (GitHub), výběr jazyka (Auto + jazyky), výběr vzhledu (auto/světlý/tmavý). **Patička:** autor (80.cz), licence MIT, GitHub.
- **Jazyk se volí automaticky** podle `navigator.languages` (první jazyk, který má slovník), jinak **angličtina jako záloha pro všechny ostatní jazyky**; volba v menu se pamatuje (`localStorage`). Texty jsou ve slovnících `lang/en.js`, `lang/cs.js` a prvky mají `data-t`; výchozí obsah HTML je anglicky (funguje bez JS i pro roboty). Snímky obrazovky se přepínají podle jazyka i vzhledu.
- Sekce: funkce, stažení, dokumentace, import a AI, váhy. K tomu `404.html`, `robots.txt`, `sitemap.xml`, `llms.txt`, `llms-full.txt`, `humans.txt`, `manifest.json`, publikované schéma importu `schema/import-v1.json` (shodné s `zygos import --schema`), OG obrázek.
- Test `internal/docscheck` hlídá úplnost překladů, shodu angličtiny se stránkou, odkazy a kotvy, menu, snímky, sitemap, schéma a shodu čísel v dokumentaci s kódem.

### K. Referenční křivka výšky a odhad výšky *(rozšíření zadání; část `metrics` hotová, export a GUI s exporterem a frontendem)*

- **Data:** referenční mediány výšky podle věku a pohlaví z WHO: *Child Growth Standards* 0–5 let (měsíčně) a *Growth Reference* 5–19 let (měsíčně) – stejný zdroj a formát (L, M, S) jako tabulka BMI, uložené v `internal/metrics/data/who_height_for_age.csv` (měsíce 0–228, staženo 2026-12-01, původ v `data/README.md`). Do 2 let WHO měří délku vleže, od 2 let výšku ve stoje, proto je v tabulce při 24 měsících malý skok. Poznámka: jde o světovou referenci, ne českou populaci (čeští dospělí jsou vyšší než medián WHO ve 19 letech).
- `ReferenceHeight(sex, ageYears) float64` – lineární interpolace mediánu `M` podle věku; za koncem tabulky (19 let) vrací poslední hodnotu (dospělá asymptota).
- **Odhad výšky `HeightAt`** vrací `HeightEstimate{Cm, Source}`, kde `Source` je `measured` (záznam v rozmezí ±3 dny od data, použije se jeho hodnota) nebo `estimated`:
  - **Mezi dvěma záznamy:** místo poměru ke křivce se interpoluje **z-skóre** výšky (poloha vůči WHO křivce) a z interpolovaného z-skóre se pomocí L, M, S pro cílový věk vypočítá výška. Je to varianta „poměr ke křivce“ z návrhu, která navíc respektuje, že rozptyl výšek se s věkem mění; pro cílový věk blízko záznamům dává prakticky stejný výsledek.
  - **Po posledním záznamu u člověka mladšího 19 let (`metrics.AdultAgeYears`):** drží se poslední z-skóre (dítě „sleduje svůj percentil“), s tlumením k průměru o 10 % z-skóre ročně (`zDampingPerYear`), z-skóre omezeným na ±4 a pojistkou: odhad nikdy neklesne pod poslední naměřenou výšku. Mezi dvěma záznamy zůstává odhad v rozmezí obou naměřených výšek. Nahrazuje dosavadní lineární extrapolaci (+2 cm).
  - **Před prvním záznamem u člověka mladšího 19 let:** stejně z prvního z-skóre (dosud se použila první výška).
  - **Bez záznamů:** referenční výška pro věk a pohlaví (`estimated`). U dospělých jde o průměr populace, takže BMI a složení těla jsou jen orientační; GUI i export to označí.
  - **Dospělí (19 let a více):** beze změny – poslední známá (resp. nejbližší) výška, interpolace mezi záznamy.
- **Export:** u výšky v historii sloupec/označení `measured` / `estimated` (`~`); `AGENTS.md` vysvětlí, že odhad využívá referenční křivku WHO podle věku a pohlaví a že z odhadnuté výšky odvozené BMI a složení těla jsou jen orientační.
- **GUI:** v grafu výšky naměřené body, odhadnutá křivka a tlumená čárkovaná referenční křivka (medián WHO) podle pohlaví; odhadnuté hodnoty se v detailu měření odliší od naměřených.
- **Testy:** `ReferenceHeight` (interpolace, hranice, za koncem tabulky), odhad u rostoucího dítěte i dospělého, hraniční věky, bez záznamů, `measured` vs. `estimated`.

### H. GUI (Wails frontend)

Levé menu se sekcemi:

1. **Přehled & grafy** – přepínač osob; grafy (váha, BMI / BMI percentil u dětí, tuk %, svaly kg, výška) s volbou období (30 d / 90 d / 1 r / vše); tabulka posledních měření s okamžitou opravou přiřazení (select osoby / zrušit / ignorovat) a smazáním.
2. **Nepřiřazená** (s počítadlem) – fronta s nápovědou matcheru, přiřazení jedním klikem, ignorovat, smazat, „Zkusit znovu spárovat“.
3. **Profily & výška** – CRUD osob (jméno, slug generovaný ze jména a editovatelný, pohlaví, datum narození, rostoucí dítě, tolerance), historie výšky s náhledem aktuální interpolované výšky, ruční přidání měření a výšky.
4. **Import** – vložení / otevření JSON nebo CSV, náhled dry-runu, potvrzení; odkaz na popis formátu a konfiguraci MCP.
5. **Zařízení** – nalezená / schválená / ignorovaná zařízení, schválení, přejmenování; diagnostika (živé pakety, uložení záznamu).
6. **Nastavení** – jazyk, složka exportu (vybrat / zrušit / exportovat vše), parametry matcheru, spouštění po přihlášení, záloha databáze (uložit kopii přes nativní dialog), konfigurace MCP.

**Stavový řádek:** stav skeneru (`Naslouchám…`, `Poslední paket před X s`, `Bluetooth vypnut`, `Chybí oprávnění` + odkaz do Nastavení systému) a tlačítko **„Vložit testovací měření“** (váha, volitelně impedance, čas, zařízení „ruční“ → `source = 'manual'`), aby šlo vše ladit bez váhy.

Živé aktualizace přes Wails eventy (`measurement:new`, `scanner:status`, `device:discovered`) – bez pollingu.

**Běh na pozadí:** měření z broadcastových vah (OKOK) se ztratí, pokud aplikace neběží – váha nemá paměť. Proto: zavření okna aplikaci neukončí (Wails `HideWindowOnClose`; na macOS zůstane v Docku a kliknutím se okno znovu ukáže, ukončení přes ⌘Q / menu), volitelné spuštění po přihlášení (`SMAppService`, macOS 13+, funguje i v sandboxu) a systémová notifikace při novém nepřiřazeném měření. Ikona v menu baru se nedělá (Wails v2 ji nemá).

---

## 7. Postup implementace

Každý krok končí zelenou kompilací a testy (`go test ./...`, `go vet`).

Váha teď není k dispozici, takže pořadí je zvolené tak, aby aplikace byla plně použitelná a otestovaná i bez ní (ruční zadání, import, testovací měření) a ověření na reálné váze bylo samostatný pozdější krok.

0. **Spike – sandbox a platforma** *(hotovo – výsledky v AGENTS.md)*: minimální Wails v2 aplikace + `tinygo.org/x/bluetooth` skener, podepsaná a sandboxovaná `.app` na macOS. Ověřit: dialog oprávnění Bluetooth, příjem reklam v sandboxu (libovolné BLE zařízení v okolí, např. telefon), souběh CoreBluetooth a Wails run loopu, že podpříkazy (`sniff`, `import`, `mcp`) spuštěné z podepsané binárky vidí stejný kontejner jako GUI, a security-scoped bookmark ke složce.
1. *(hotovo)* `git init`, Go modul `github.com/heptau/zygos`, `LICENSE` (MIT), adresářová struktura, `Makefile` (build, podpis, entitlements podle OmniDB, verze z `VERSION`), `AGENTS.md`, `CHANGELOG.md`.
2. *(hotovo)* `internal/store` – migrace, triggery `data_rev`, CRUD osob, výšek, zařízení, měření, settings + testy (dočasná DB, souběh dvou spojení).
3. *(hotovo)* `internal/metrics` – kalibrace, `HeightAt`, BIA vzorce, BMR, BMI z-skóre a percentil WHO 5–19 let (tabulka LMS staženo z who.int 2026-12-01, původ v `internal/metrics/data/README.md`) + testy (dospělí / děti / chybějící impedance / chybějící výška).
3b. *(hotovo)* `internal/metrics` – referenční křivka výšky (`ReferenceHeight`) a odhad výšky (`HeightAt`) podle kapitoly 6K + testy. Zbývá označení `measured`/`estimated` v exportu a v grafech (kroky 6 a 8).
4. *(hotovo)* `internal/matcher` – + testy (jedna osoba, dvě blízké osoby, dlouhá pauza, osoba bez historie).
5. *(hotovo)* `internal/importer` + CLI (`import`, `persons`, `--schema`) + testy (validace, deduplikace, dry-run, transakce, CSV).
6. *(hotovo; bookmark v sandboxu se ověří s GUI)* `internal/exporter` + `internal/platform` (datový adresář, security-scoped bookmarks pro darwin, no-op jinde) + testy (golden files, determinismus, atomický zápis, reakce na `data_rev`).
7. *(hotovo)* `internal/i18n` + katalogy cs/en + test úplnosti + `frontend/i18n.js` (Node testy v `tests/js`).
8. *(hotovo)* `internal/api` (fasáda pro GUI) + `app.go` + frontend – všech 6 sekcí + diagnostika, vlastní SVG grafy místo uPlot (bez závislosti), stavový řádek, ruční zadání, import, testovací měření, vývojový server `cmd/zygos-dev`. Chybí: spouštění po přihlášení a systémové notifikace (viz AGENTS.md).
9. *(hotovo)* `internal/mcpserver` + podpříkaz `mcp` + karta s konfigurací v GUI + testy (in-memory MCP klient, stdio e2e). Server má přesně 4 nástroje (`get_import_format`, `list_persons`, `get_measurements`, `import_data`); `dry_run` je povinný parametr, žádný nástroj nemění ani nemaže existující data.
10. *(hotovo, driver provizorní)* `internal/device` + `okok` driver + `internal/session` + `internal/pipeline` – stabilizace po vahách, schvalování nových vah, uložení surové hodnoty, párování, události do GUI, `sniff` s dekódováním, diagnostika s označením rozpoznaných vah. **Stav OKOK driveru podle veřejných zdrojů** (komunitní reverzní inženýrství, zdroje se v detailech rozcházejí): dekóduje se jen to, co mají zdroje podložené zachycenými rámci: rodina `C0` (15 B, váha big-endian ve stotinách/desetinách kg, bit 0 vlastností = měření hotové; reálné rámce z openScale #1177 a BodyScale) a rodina `V20` (company id 0x20CA, XOR kontrolní součet; bez zachyceného rámce, testy ze zdokumentovaného rozložení). **Nedekódují se** V11, 0xF0FF, libry/stones/jin ani šifrované rámce. **Impedance se z broadcastu NEdekóduje:** pole, které zdroje označují jako impedanci, je na všech zachycených jednotkách konstanta (600/500 Ω), skutečná impedance je zřejmě v šifrovaných rámcích nebo přes GATT. Bez impedance se počítá jen BMI, ideální váha a BMR; tělesné složení z této váhy tedy nemusí být dostupné. Ověření na skutečné váze je krok 12.
11. *(hotovo; publikování je na vás)* Release: `scripts/release`, GitHub Release (zip pro arm64 + intel), Homebrew cask `zygos.rb` v `heptau/homebrew-tap` (vzor `omnidb.rb`: odstranění karantény, `binary` pro CLI `zygos`, `uninstall quit`, `zap` cesty kontejneru), `README.md` (instalace, build, oprávnění Bluetooth na macOS / Linux – BlueZ / Windows, MCP, formát importu, přesnost metrik), web v `docs/` (cs + en, snímky obrazovky z hotového GUI, `llms.txt`, JSON Schema) a zapnutí GitHub Pages.
11b. *(hotovo, ikona v liště a oznámení ověřeny jen spuštěním aplikace)* Provozní komfort: `INDEX.md` v exportu (přehled domácnosti s časem posledního vážení), ikona v liště macOS s počtem měření čekajících na přiřazení, systémová oznámení (nové měření, nepřiřazené měření, nová nebo neschválená váha; vypínají se v nastavení), start při přihlášení (SMAppService). Automatická záloha: `internal/backup`, jedna kopie denně do složky, kterou uživatel vybere (bez složky se nezálohuje), uchovává se 7. Import historie z aplikace OKOK (.xlsx, jen datum, čas a hmotnost). Štítky k měření: pevný seznam 7 štítků + poznámka, úprava v přehledu i ve frontě, import (`tags`), export (sloupce Tags a Note). Zbývá z návrhu: průvodce kalibrací, tárování, pásma v grafech.
12. **Až bude váha k dispozici:** `zygos sniff`, zachycení paketů (několik osob, bosky = s impedancí / v ponožkách = bez), doladění OKOK driveru a nahrazení provizorních fixtures reálnými.
    *Průběžně (2026-12-02):* rodina `C0` ve stotinách kg ověřena na vlastní váze (3 vážení, 76,85 kg = displej, příznak „hotovo“ sedí), rámce jsou ve fixtures. Bajty 4–5 jsou hned po probuzení 0, jinak 6000, i když na váze někdo stojí → impedance v broadcastu není. Bajty 6–7 (`0A 11`) jsou konstantní; teplota z displeje (17 → 19 °C) v rámci není. Ověřeno i naboso: finální rámec je stejný jako v botách (bajty 4–5 = 6000), impedance v broadcastu tedy není vůbec. Tuk v exportu aplikace OKOK přitom sleduje BMI téměř přesně (tuk ≈ BMI − 0,7 až 1,0 u každého řádku), aplikace ho tedy zřejmě dopočítává z hmotnosti, výšky a věku, ne z impedance. Zygos to nenapodobuje (žádné odhady bez měření). Neověřeno: další osoby. Váha Silvercrest SPWD 180 I1 nevysílá nic (nemá Bluetooth).
    *Další driver (2026-12-02, provizorní):* `internal/device/miscale` pro Xiaomi Mi Body Composition Scale 2 (service data 0x181B, 13 B, hmotnost /200 kg, impedance LE na bajtech 9–10, příznaky 0x02 impedance / 0x20 ustáleno / 0x80 sesazeno). Podle veřejných zdrojů, neověřeno na vlastní váze; až bude k dispozici, stejný postup se `sniff` jako u OKOK. Novější Xiaomi (S200, S400) vysílají šifrovaný MiBeacon s bindkey.
    *Rozšíření ovladačů (2026-12-02, vše provizorní, bez vlastní váhy):* Mi Smart Scale 1/2 (0x181D), Xiaomi S200/S400/S400 Pro (šifrované, bindkey + MAC zadané u váhy), připojování k vahám přes GATT
    (Renpho/QN a Lefu, standardní váhy Beurer/Sanitas s jedním uživatelem Zygosu na váze). Podrobnosti a zdroje v `internal/device/PROTOCOLS.md`. Později přidán ovladač `beurerold` (starý protokol Beurer/Sanitas: BF700/710/800, SBF70, Silvercrest SBF75; provizorní). Neimplementováno: JieLi autentizace novějších QN vah. Ověření na skutečných vahách až budou k dispozici (záznam `sniff`, u připojovaných vah log aplikace).
13. (Fáze 2) driver pro standardní BLE Weight Scale / Body Composition Service, další drivery podle potřeby; winget a další distribuční kanály.

---

## 8. Mimo rozsah (zatím)

- Jiná zařízení než váhy (tlakoměr, teploměr…) – rozhraní driveru to nevylučuje, ale schéma a GUI se rozšíří až budou potřeba.
- Synchronizace mezi počítači, cloud, mobilní aplikace.
- Přímé čtení dat aplikace OKOK (nemá veřejný export) – řeší se převodem do importního formátu (ručně nebo přes AI/MCP).
- Winget, App Store a další distribuční kanály.
- Lokální HTTP API.

---

## 9. Rozhodnutí a otevřené otázky

**Rozhodnuto:**
- UI česky a anglicky, připraveno na další jazyky.
- Export pro AI agenty vždy anglicky.
- Wails v2; zavřením okna se aplikace neukončí. Původně bez ikony v menu baru; nově (krok 11b) ji aplikace na macOS má: bez ní se na ranní vážení snadno zapomene aplikaci spustit.
- Distribuce přes GitHub Releases + Homebrew (`heptau/homebrew-tap`); winget později.
- Váha teď není k dispozici → BLE část se ověří na reálné váze až později (krok 12). Impedanci váha nejspíš měří, tep nejspíš ne.
- Starší data: ruční zadání v GUI + importní formát přes GUI, CLI a MCP.

- Bundle ID `cz.80.zygos`, repozitář a Go modul `github.com/heptau/zygos`, licence MIT.
- Web projektu jako statické HTML v `docs/` publikované přes GitHub Pages na `https://zygos.80.cz/` (homepage v Homebrew casku i v `Info.plist`/About dialogu).

**Otevřené otázky:** žádné.

---

## 10. Hlavní změny oproti původnímu zadání

| Původně | Nově | Proč |
|---|---|---|
| Aplikace jen pro OKOK | Rozhraní driverů + registr, OKOK jako první | Univerzálnost, další váhy bez zásahu do jádra |
| Ukládat vše, co váha vyšle | Tabulka `devices`, schvalování zařízení | Nezaznamenávat váhy sousedů, podpora více vah |
| `device_mac` | `devices.address` | macOS CoreBluetooth MAC adresu neposkytuje, jen UUID |
| `data/scale.db` (relativně) | Datový adresář OS, `--data-dir` | Sandbox – relativní cesty a zápis vedle binárky nefungují |
| Export vždy do `data/people/` | Jen pokud je zvolena složka; jen dotčená osoba; security-scoped bookmark | Požadavek + sandbox |
| `raw_hex NOT NULL` | `raw_payload` nullable + `source` | Ruční / testovací / importovaná měření nemají paket |
| Stav `unassigned` pro ignorovaná | Nový stav `ignored` | Nemazat data, umožnit vrácení |
| `W_last` = poslední vážení | Medián posledních 3 za 30 dní | Odolnost vůči jednomu odlehlému vážení (oblečení, batoh) |
| Nejednoznačné pravidlo „1 shoda + 1,5 kg“ | Přesně definované, nastavitelné, se zdůvodněním pro GUI | Jednoznačná implementace a testy |
| Debounce 15 s pevně | Stavový automat vážení (konec po N s / `Final`) + 15 s | Spolehlivě jedno měření za vážení, i s dopočtem impedance |
| Dospělé BIA vzorce i pro děti | Děti: BMI percentil WHO, BIA jen kde to dává smysl | Odborná správnost |
| `formula_version` jen ve frontmatteru | Konstanta v kódu, při změně se přegeneruje export | Reprodukovatelnost |
| `last_updated` = čas generování | Čas poslední změny dat | Deterministický výstup (git diff) |
| „Bez CGO“ | Bez externích runtime; CGO jen kvůli Wails/CoreBluetooth | Na macOS se CGO vyhnout nelze |
| Wails v2 nebo v3 | Wails v2 | Ověřené v OmniDB včetně sandboxu |
| Chart.js nebo uPlot | uPlot | Menší, určený pro časové řady |
| Kroky začínají storem | Krok 0 = BLE spike v sandboxu + zachycení paketů | Největší riziko ověřit první; reálná data pro testy |
| GUI: 3 sekce | + Zařízení, Nastavení, Diagnostika v GUI | Schvalování vah, složka exportu, ladění nových vah |
| — | Běh na pozadí, notifikace, záloha DB | Broadcastová váha nemá paměť – zavřená aplikace = ztracené měření |
| — | Ruční zadání + importní formát, CLI `zygos import`, MCP server `zygos mcp` | Starší data z libovolného zdroje, i přes AI agenta |
| Export spouštěný událostí v procesu | `persons.data_rev` (triggery) + revize v `settings` | Funguje i pro změny z CLI/MCP a po restartu |
| — | i18n cs/en s testem úplnosti katalogů | Požadavek na více jazyků; chybějící překlad nesmí projít potichu |
| — | Homebrew cask, release skript | Distribuce jako OmniDB |
| — | Web v `docs/` pro GitHub Pages (cs + en, `llms.txt`, JSON Schema importu) | Prezentace, návod k instalaci a podklady pro AI agenty |
