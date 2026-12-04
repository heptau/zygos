// Package docscheck holds tests of the website in docs/: a single static page
// for GitHub Pages whose texts are translated in the browser (docs/lang/*.js),
// with English as the fallback for every other language.
package docscheck

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/heptau/zygos/internal/importer"
	"github.com/heptau/zygos/internal/matcher"
	"github.com/heptau/zygos/internal/store"
)

const (
	docs = "../../docs"
	base = "https://zygos.80.cz"
)

var languages = []string{"en", "cs", "es", "de", "pt", "fr", "it", "pl", "nl"} // the languages with a dictionary; English first (the fallback)

func read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(docs, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func dictionary(t *testing.T, lang string) map[string]string {
	t.Helper()
	src := read(t, "lang/"+lang+".js")
	start := strings.Index(src, "ZYGOS_TRANSLATIONS."+lang+" = {")
	if start < 0 {
		t.Fatalf("lang/%s.js does not define ZYGOS_TRANSLATIONS.%s", lang, lang)
	}
	body := src[start+len("ZYGOS_TRANSLATIONS."+lang+" = "):]
	body = body[:strings.LastIndex(body, "}")+1]
	var d map[string]string
	if err := json.Unmarshal([]byte(body), &d); err != nil {
		t.Fatalf("lang/%s.js: %v", lang, err)
	}
	return d
}

// defaults returns the default (English) inner HTML of every element with a data-t attribute. The elements of
// the page never nest an element of the same name, so the first closing tag ends them.
func defaults(page string) map[string]string {
	out := map[string]string{}
	attr := regexp.MustCompile(`\sdata-t="([^"]+)"`)
	for _, loc := range attr.FindAllStringSubmatchIndex(page, -1) {
		open := strings.LastIndex(page[:loc[0]], "<")
		name := regexp.MustCompile(`^<(\w+)`).FindStringSubmatch(page[open:])[1]
		gt := strings.Index(page[loc[1]:], ">") + loc[1] + 1
		end := strings.Index(page[gt:], "</"+name+">")
		if end < 0 {
			continue
		}
		out[page[loc[2]:loc[3]]] = page[gt : gt+end]
	}
	return out
}

func norm(s string) string { return strings.Join(strings.Fields(s), " ") }

// plain turns the non-breaking spaces Typolima inserts (scripts/typolima.py) into ordinary ones.
func plain(s string) string {
	return strings.NewReplacer("&nbsp;", " ", "\u00a0", " ", "\u202f", " ").Replace(s)
}

func TestRequiredFilesExist(t *testing.T) {
	for _, f := range []string{"index.html", "style.css", "script.js", "lang/en.js", "lang/cs.js", "lang/es.js", "lang/de.js", "lang/pt.js", "lang/fr.js", "lang/it.js", "lang/pl.js", "lang/nl.js", "favicon.png", "icon-512.png", "apple-icon.png", "og-image.png",
		"manifest.json", "robots.txt", "sitemap.xml", "llms.txt", "llms-full.txt", "humans.txt", "404.html", "CNAME", ".nojekyll", "schema/import-v1.json"} {
		if st, err := os.Stat(filepath.Join(docs, f)); err != nil || st.Size() == 0 && f != ".nojekyll" {
			t.Errorf("docs/%s is missing or empty", f)
		}
	}
	if strings.TrimSpace(read(t, "CNAME")) != "zygos.80.cz" {
		t.Error("CNAME")
	}
	var stray []string
	_ = filepath.WalkDir(docs, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == ".DS_Store" {
			stray = append(stray, p)
		}
		return nil
	})
	if len(stray) > 0 {
		t.Errorf("stray files: %v", stray)
	}
}

// The page works without JavaScript in English, and with it in the language of the browser.
func TestTranslationsAreCompleteAndTheEnglishOneMatchesThePage(t *testing.T) {
	en := dictionary(t, "en")
	page := read(t, "index.html")

	keys := func(m map[string]string) []string {
		var k []string
		for key := range m {
			k = append(k, key)
		}
		sort.Strings(k)
		return k
	}
	for _, lang := range languages {
		d := dictionary(t, lang)
		var missing, extra []string
		for k := range en {
			if _, ok := d[k]; !ok {
				missing = append(missing, k)
			}
		}
		for k := range d {
			if _, ok := en[k]; !ok {
				extra = append(extra, k)
			}
		}
		if len(missing) > 0 || len(extra) > 0 {
			t.Errorf("dictionaries differ: missing in %s %v, extra in %s %v", lang, missing, lang, extra)
		}
		for k, v := range d {
			if strings.TrimSpace(v) == "" {
				t.Errorf("%s: %q is empty", lang, k)
			}
		}
	}

	used := map[string]bool{"meta.title": true, "meta.description": true}
	for key, html := range defaults(page) {
		used[key] = true
		want, ok := en[key]
		if !ok {
			t.Errorf("data-t=%q is not in the dictionaries", key)
			continue
		}
		if norm(html) != norm(want) {
			t.Errorf("the default text of %q in index.html differs from lang/en.js:\n page: %s\n  en: %s", key, norm(html), norm(want))
		}
	}
	for _, attr := range []string{"data-t-title", "data-t-alt"} {
		for _, m := range regexp.MustCompile(attr+`="([^"]+)"`).FindAllStringSubmatch(page, -1) {
			used[m[1]] = true
			if _, ok := en[m[1]]; !ok {
				t.Errorf("%s=%q is not in the dictionaries", attr, m[1])
			}
		}
	}
	var unused []string
	for _, k := range keys(en) {
		if !used[k] {
			unused = append(unused, k)
		}
	}
	if len(unused) > 0 {
		t.Errorf("translation keys not used by the page: %v", unused)
	}
	// The head text of the page is the English text too.
	for key, re := range map[string]string{"meta.title": `<title>([^<]+)</title>`, "meta.description": `<meta name="description" content="([^"]+)"`} {
		if m := regexp.MustCompile(re).FindStringSubmatch(page); m == nil || m[1] != en[key] {
			t.Errorf("index.html %s differs from lang/en.js", key)
		}
	}
}

// Inline links of the translated texts lead somewhere that exists, in every language.
func TestLinksInsideTheTextsResolve(t *testing.T) {
	page := read(t, "index.html")
	ids := map[string]bool{}
	for _, m := range regexp.MustCompile(`\sid="([^"]+)"`).FindAllStringSubmatch(page, -1) {
		ids[m[1]] = true
	}
	href := regexp.MustCompile(`href=\\?"([^"\\]+)\\?"`)
	check := func(where, src string) {
		for _, m := range href.FindAllStringSubmatch(src, -1) {
			link := m[1]
			switch {
			case strings.HasPrefix(link, "#"):
				if !ids[link[1:]] {
					t.Errorf("%s: anchor %s does not exist", where, link)
				}
			case strings.HasPrefix(link, "http"), strings.HasPrefix(link, "mailto:"):
			default:
				if _, err := os.Stat(filepath.Join(docs, link)); err != nil {
					t.Errorf("%s: %s does not exist", where, link)
				}
			}
		}
	}
	check("index.html", page)
	for _, lang := range languages {
		for k, v := range dictionary(t, lang) {
			check(lang+":"+k, v)
		}
	}
	for _, id := range []string{"top", "features", "download", "docs", "import", "devices"} {
		if !ids[id] {
			t.Errorf("the page has no #%s", id)
		}
		if id != "top" && !strings.Contains(page, `href="#`+id+`"`) {
			t.Errorf("the navigation does not link to #%s", id)
		}
	}
	// Local files used by the page.
	for _, m := range regexp.MustCompile(`(?:src|href)="([^"#]+)"`).FindAllStringSubmatch(page, -1) {
		if strings.HasPrefix(m[1], "http") {
			continue
		}
		if _, err := os.Stat(filepath.Join(docs, m[1])); err != nil {
			t.Errorf("index.html refers to %s which does not exist", m[1])
		}
	}
}

// What the owner's other projects have: a language menu, a theme menu, sponsor, GitHub, and the author in the footer.
func TestHeaderAndFooterLikeTheOtherProjects(t *testing.T) {
	page := read(t, "index.html")
	for _, want := range []string{
		`href="https://github.com/sponsors/heptau"`, `nav-heart`,
		`href="https://github.com/heptau/zygos"`, `nav-star`,
		`class="lang-dropdown"`, `data-lang-value="auto"`, `class="theme-dropdown"`,
		`data-theme-value="auto"`, `data-theme-value="light"`, `data-theme-value="dark"`,
		`class="footer-author"`, `href="https://www.80.cz/"`, `Zbyněk Vanžura`,
		`href="https://opensource.org/licenses/MIT"`, `class="footer-link gh-link"`,
		`<script src="lang/en.js">`, `<script src="lang/cs.js">`, `<script src="lang/es.js">`, `<script src="lang/de.js">`, `<script src="lang/pt.js">`, `<script src="lang/fr.js">`, `<script src="lang/it.js">`, `<script src="lang/pl.js">`, `<script src="lang/nl.js">`, `<script src="script.js">`,
		`name="color-scheme"`, `rel="canonical" href="` + base + `/"`, `og:image`, `application/ld+json`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	for _, lang := range languages {
		if !strings.Contains(page, `data-lang-value="`+lang+`"`) {
			t.Errorf("the language menu lacks %s", lang)
		}
	}
	if n := strings.Count(page, `data-lang-value=`); n != len(languages)+1 {
		t.Errorf("the language menu has %d entries, want %d (auto + the dictionaries)", n, len(languages)+1)
	}
	// Texts of the controls exist in every language.
	for _, lang := range languages {
		d := dictionary(t, lang)
		for _, k := range []string{"header.sponsor", "header.star", "header.lang", "header.theme", "theme.auto", "theme.light", "theme.dark", "footer.license"} {
			if d[k] == "" {
				t.Errorf("%s lacks %s", lang, k)
			}
		}
	}
}

// Automatic language with English as the fallback: the logic of the inline head script and script.js.
func TestLanguageAndThemeLogic(t *testing.T) {
	page, js := read(t, "index.html"), read(t, "script.js")
	list := "['" + strings.Join([]string{"cs", "en", "es", "de", "pt", "fr", "it", "pl", "nl"}, "','") + "']"
	if !strings.Contains(page, list) {
		t.Errorf("the inline script must know the languages %s", list)
	}
	for _, want := range []string{
		"navigator.languages", ".split('-')[0]", "return 'en'", "translations[s]", // first supported language of the browser, else English
		"zygos_lang", "zygos_theme", "'auto'", "data-t-title", "data-t-alt", "document.title", "prefers-color-scheme",
		"-dark", ".webp", "matchMedia",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("script.js lacks %q", want)
		}
	}
	if !strings.Contains(page, "if(!l||l==='auto')l='en'") {
		t.Error("the inline script must fall back to English")
	}
	// Both scripts use the same storage keys.
	for _, key := range []string{"zygos_lang", "zygos_theme"} {
		if !strings.Contains(page, key) || !strings.Contains(js, key) {
			t.Errorf("%s must be used by the inline script and script.js", key)
		}
	}
}

func TestScreenshotsExistForTheirLanguagesAndThemes(t *testing.T) {
	page := read(t, "index.html")
	// Only these languages have screenshots of their own; every other one shows the English ones (script.js).
	shotLanguages := []string{"en", "cs"}
	shots := map[string]string{"overview": "overview", "queue": "unassigned", "scales": "scales"}
	for key, file := range shots {
		if !strings.Contains(page, `data-img="`+key+`"`) {
			t.Errorf("the page has no screenshot %q", key)
		}
		for _, lang := range shotLanguages {
			for _, theme := range []string{"", "-dark"} {
				name := fmt.Sprintf("assets/img/%s%s-%s.webp", file, theme, lang)
				if st, err := os.Stat(filepath.Join(docs, name)); err != nil || st.Size() < 5000 {
					t.Errorf("%s is missing", name)
				}
			}
		}
	}
	entries, _ := os.ReadDir(filepath.Join(docs, "assets", "img"))
	if len(entries) != len(shots)*len(shotLanguages)*2 {
		t.Errorf("assets/img has %d files, want %d", len(entries), len(shots)*len(shotLanguages)*2)
	}
	js := read(t, "script.js")
	for key, file := range shots {
		if !strings.Contains(js, key+": '"+file+"'") {
			t.Errorf("script.js does not map %s to %s", key, file)
		}
	}
}

func TestSitemapRobotsLlmsAndSchema(t *testing.T) {
	if !strings.Contains(read(t, "sitemap.xml"), "<loc>"+base+"/</loc>") {
		t.Error("sitemap")
	}
	if !strings.Contains(read(t, "robots.txt"), "Sitemap: "+base+"/sitemap.xml") {
		t.Error("robots.txt must point to the sitemap")
	}
	if !strings.Contains(read(t, "404.html"), "noindex") {
		t.Error("404 must not be indexed")
	}
	if got := read(t, "schema/import-v1.json"); got != importer.Schema() {
		t.Error("docs/schema/import-v1.json differs from importer.Schema(): regenerate it with `zygos import --schema > docs/schema/import-v1.json`")
	}
	if !strings.Contains(importer.Schema(), `"$id": "`+base+`/schema/import-v1.json"`) {
		t.Error("the schema $id must be its published address")
	}
	llms := read(t, "llms.txt")
	for _, want := range []string{base + "/schema/import-v1.json", base + "/llms-full.txt", "#devices"} {
		if !strings.Contains(llms, want) {
			t.Errorf("llms.txt lacks %s", want)
		}
	}
	full := read(t, "llms-full.txt")
	for _, want := range []string{`"title": "Zygos import"`, "usual weight", "MCP"} {
		if !strings.Contains(full, want) {
			t.Errorf("llms-full.txt lacks %q", want)
		}
	}
	var manifest map[string]any
	if err := json.Unmarshal([]byte(read(t, "manifest.json")), &manifest); err != nil || manifest["name"] != "Zygos" {
		t.Errorf("manifest.json: %v", err)
	}
}

// The numbers the documentation quotes are the numbers the code uses.
func TestDocumentationQuotesTheRealDefaults(t *testing.T) {
	cfg := matcher.DefaultConfig()
	for lang, comma := range map[string]bool{"en": false, "cs": true} {
		num := func(v float64) string {
			s := fmt.Sprintf("%g", v)
			if comma {
				s = strings.ReplaceAll(s, ".", ",")
			}
			return s
		}
		text := plain(dictionary(t, lang)["docs.match_text"])
		for name, want := range map[string]string{
			"tolerance":      num(store.DefaultToleranceKg) + " kg",
			"gap":            num(cfg.AmbiguityGapKg) + " kg",
			"drift per day":  num(cfg.DriftPerDayKg) + " kg",
			"drift cap":      num(cfg.MaxDriftKg) + " kg",
			"reference days": fmt.Sprintf("%g", cfg.RefWindowDays),
		} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: docs.match_text does not mention the %s (%q)", lang, name, want)
			}
		}
		if !strings.Contains(plain(dictionary(t, lang)["docs.height_text"]), "3 ") {
			t.Errorf("%s: docs.height_text should state the 3-day window", lang)
		}
	}
}
