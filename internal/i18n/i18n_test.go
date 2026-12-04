package i18n

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// raw reads the keys of a locale file in order, so duplicates (which a map would hide) are found.
func rawKeys(t *testing.T, code string) []string {
	t.Helper()
	data, err := localesFS.ReadFile("locales/" + code + ".json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		t.Fatalf("%s: not a JSON object", code)
	}
	var keys []string
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		var v string
		if err := dec.Decode(&v); err != nil {
			t.Fatalf("%s: value of %v is not a string: %v", code, k, err)
		}
		keys = append(keys, k.(string))
	}
	return keys
}

var pluralRE = regexp.MustCompile(`^(.+)\.(one|few|other)$`)
var keyRE = regexp.MustCompile(`^[a-z0-9_]+(\.[A-Za-z0-9_]+)*$`)

// baseKeys maps each key without a plural suffix, and each plural family
// (listed without its suffix), to its forms.
func families(c Catalog) (plain map[string]string, plural map[string]map[string]string) {
	plain, plural = map[string]string{}, map[string]map[string]string{}
	for k, v := range c {
		if m := pluralRE.FindStringSubmatch(k); m != nil {
			if plural[m[1]] == nil {
				plural[m[1]] = map[string]string{}
			}
			plural[m[1]][m[2]] = v
			continue
		}
		plain[k] = v
	}
	return
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestCatalogsAreWellFormed(t *testing.T) {
	for _, l := range Languages {
		seen := map[string]bool{}
		for _, k := range rawKeys(t, l.Code) {
			if seen[k] {
				t.Errorf("%s: duplicate key %q", l.Code, k)
			}
			seen[k] = true
			if !keyRE.MatchString(k) {
				t.Errorf("%s: key %q is not lower-case dot-namespaced", l.Code, k)
			}
		}
		for k, v := range catalogs[l.Code] {
			if strings.TrimSpace(v) == "" {
				t.Errorf("%s: %q is empty", l.Code, k)
			}
			if v != strings.TrimSpace(v) {
				t.Errorf("%s: %q has leading or trailing space", l.Code, k)
			}
			if strings.Count(v, "{") != strings.Count(v, "}") {
				t.Errorf("%s: %q has unbalanced braces: %q", l.Code, k, v)
			}
		}
	}
	if Languages[0].Code != DefaultLanguage {
		t.Error("English must be the first language")
	}
}

// Every language has exactly the keys of English, with the plural forms its rules need,
// and every translation uses the same placeholders as the English text.
func TestCatalogsAreComplete(t *testing.T) {
	enPlain, enPlural := families(catalogs["en"])
	for _, l := range Languages[1:] {
		plain, plural := families(catalogs[l.Code])
		if got, want := sortedKeys(plain), sortedKeys(enPlain); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: plain keys differ from English: missing %v, extra %v", l.Code, diff(want, got), diff(got, want))
		}
		if got, want := sortedKeys(plural), sortedKeys(enPlural); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: plural families differ from English: missing %v, extra %v", l.Code, diff(want, got), diff(got, want))
		}
		for k, en := range enPlain {
			if tr, ok := plain[k]; ok && !reflect.DeepEqual(placeholders(tr), placeholders(en)) {
				t.Errorf("%s: %q uses placeholders %v, English %v", l.Code, k, placeholders(tr), placeholders(en))
			}
		}
		for k, forms := range plural {
			for _, need := range pluralForms(l.Code) {
				if _, ok := forms[need]; !ok {
					t.Errorf("%s: %q lacks the plural form %q", l.Code, k, need)
				}
			}
			for form := range forms {
				if !contains(pluralForms(l.Code), form) {
					t.Errorf("%s: %q has the form %q, which the language does not use", l.Code, k, form)
				}
			}
			for form, tr := range forms {
				if !reflect.DeepEqual(placeholders(tr), placeholders(enPlural[k]["other"])) {
					t.Errorf("%s: %q.%s uses placeholders %v, English %v", l.Code, k, form, placeholders(tr), placeholders(enPlural[k]["other"]))
				}
			}
		}
	}
	// English itself: "other" is mandatory, "one" and "other" only.
	for k, forms := range enPlural {
		if forms["other"] == "" || forms["one"] == "" || len(forms) != 2 {
			t.Errorf("en: plural family %q must have exactly one and other: %v", k, forms)
		}
	}
}

func diff(a, b []string) []string {
	var out []string
	for _, x := range a {
		if !contains(b, x) {
			out = append(out, x)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Keys used in the frontend must exist: data-i18n="key" attributes and t("key") / tn("key") calls.
func TestFrontendKeysExist(t *testing.T) {
	attr := regexp.MustCompile(`data-i18n(?:-[a-z]+)?="([^"]+)"`)
	call := regexp.MustCompile(`\btn?\(\s*["']([a-z0-9_]+(?:\.[A-Za-z0-9_]+)+)["']`)
	dynamic := regexp.MustCompile("\\bt[n]?\\(`([a-z0-9_.]+)\\.\\$\\{")
	callN := regexp.MustCompile(`\btn\(\s*["']([a-z0-9_]+(?:\.[A-Za-z0-9_]+)+)["']`)
	_, enPlural := families(catalogs["en"])
	var files []string
	err := filepath.WalkDir(filepath.Join("..", "..", "frontend"), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "vendor" || d.Name() == "wailsjs") {
			return filepath.SkipDir
		}
		if ext := filepath.Ext(path); !d.IsDir() && (ext == ".html" || ext == ".js" || ext == ".mjs") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no frontend files found: the path is wrong")
	}
	for _, f := range files {
		src, _ := os.ReadFile(f)
		for _, m := range attr.FindAllStringSubmatch(string(src), -1) {
			if _, ok := catalogs["en"][m[1]]; !ok {
				t.Errorf("%s: unknown key %q in %s", f, m[1], m[0])
			}
		}
		for _, m := range call.FindAllStringSubmatch(string(src), -1) {
			if _, ok := catalogs["en"][m[1]]; !ok && enPlural[m[1]] == nil {
				t.Errorf("%s: unknown key %q", f, m[1])
			}
		}
		// t(`prefix.${x}`): some key must exist under the prefix.
		for _, m := range dynamic.FindAllStringSubmatch(string(src), -1) {
			found := false
			for k := range catalogs["en"] {
				if strings.HasPrefix(k, m[1]+".") {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%s: no key under the dynamic prefix %q", f, m[1])
			}
		}
		for _, m := range callN.FindAllStringSubmatch(string(src), -1) {
			if enPlural[m[1]] == nil {
				t.Errorf("%s: tn() needs a plural key, %q is not one", f, m[1])
			}
		}
	}
}

func TestResolve(t *testing.T) {
	cases := []struct {
		pref   string
		system []string
		want   string
	}{
		{"cs", nil, "cs"},
		{"en", []string{"cs-CZ"}, "en"}, // an explicit choice beats the system
		{"auto", []string{"cs-CZ", "en-US"}, "cs"},
		{"auto", []string{"ja-JP", "cs", "en"}, "cs"}, // the first supported one in the order of preference
		{"auto", []string{"de-DE", "cs"}, "de"},
		{"auto", []string{"pt-BR"}, "pt"},
		{"auto", []string{"en-GB"}, "en"},
		{"auto", []string{"CS_cz"}, "cs"},
		{"auto", []string{"ja", "ko"}, "en"},
		{"auto", nil, "en"},
		{"", []string{"cs"}, "cs"},
		{"xx", []string{"cs"}, "cs"}, // a stale or invalid stored value
	}
	for _, c := range cases {
		if got := Resolve(c.pref, c.system...); got != c.want {
			t.Errorf("Resolve(%q, %v) = %q, want %q", c.pref, c.system, got, c.want)
		}
	}
}

func TestTranslate(t *testing.T) {
	if got := T("cs", "person.delete_confirm", "name", "Jan"); got != "Smazat osobu Jan? Její měření se vrátí mezi nepřiřazená." {
		t.Errorf("cs: %q", got)
	}
	if got := T("en", "status.last_packet", "seconds", 12); got != "Last packet 12 s ago" {
		t.Errorf("en: %q", got)
	}
	// A placeholder without a value stays visible; a value holding braces is not expanded again.
	if got := T("en", "status.last_packet"); got != "Last packet {seconds} s ago" {
		t.Errorf("missing value: %q", got)
	}
	if got := T("en", "status.last_packet", "seconds", "{x}", "x", "boom"); got != "Last packet {x} s ago" {
		t.Errorf("single pass: %q", got)
	}
	// An unknown key shows itself; an unknown language falls back to English.
	if got := T("cs", "no.such.key"); got != "no.such.key" {
		t.Errorf("unknown key: %q", got)
	}
	if got := T("xx", "common.save"); got != "Save" {
		t.Errorf("unknown language: %q", got)
	}
}

func TestPluralRulesOfOtherLanguages(t *testing.T) {
	cases := []struct {
		lang string
		n    int
		want string
	}{
		{"pl", 1, "one"}, {"pl", 2, "few"}, {"pl", 4, "few"}, {"pl", 5, "other"}, {"pl", 12, "other"}, {"pl", 14, "other"},
		{"pl", 22, "few"}, {"pl", 112, "other"}, {"pl", 0, "other"},
		{"fr", 0, "one"}, {"fr", 1, "one"}, {"fr", 2, "other"},
		{"de", 1, "one"}, {"de", 0, "other"}, {"es", 2, "other"}, {"nl", 1, "one"}, {"it", 1, "one"}, {"pt", 1, "one"},
	}
	for _, c := range cases {
		if got := pluralForm(c.lang, c.n); got != c.want {
			t.Errorf("pluralForm(%s, %d) = %s, want %s", c.lang, c.n, got, c.want)
		}
	}
}

func TestPlurals(t *testing.T) {
	cs := map[int]string{
		0: "0 nepřiřazených měření", 1: "1 nepřiřazené měření", 2: "2 nepřiřazená měření", 4: "4 nepřiřazená měření",
		5: "5 nepřiřazených měření", 11: "11 nepřiřazených měření", 12: "12 nepřiřazených měření", 21: "21 nepřiřazených měření",
		100: "100 nepřiřazených měření",
	}
	for n, want := range cs {
		if got := Tn("cs", "unassigned.count", n); got != want {
			t.Errorf("cs %d: %q, want %q", n, got, want)
		}
	}
	en := map[int]string{0: "0 unassigned measurements", 1: "1 unassigned measurement", 2: "2 unassigned measurements", 21: "21 unassigned measurements"}
	for n, want := range en {
		if got := Tn("en", "unassigned.count", n); got != want {
			t.Errorf("en %d: %q, want %q", n, got, want)
		}
	}
	// Extra placeholders work next to {n}; an unknown language uses English rules.
	if got := Tn("xx", "person.age", 3); got != "3 years" {
		t.Errorf("xx: %q", got)
	}
	// A language lacking a form falls back to .other, then to English.
	saved := catalogs["cs"]
	defer func() { catalogs["cs"] = saved }()
	catalogs["cs"] = Catalog{"person.age.other": "{n} let"}
	if got := Tn("cs", "person.age", 3); got != "3 let" {
		t.Errorf("missing .few: %q", got)
	}
	catalogs["cs"] = Catalog{}
	if got := Tn("cs", "person.age", 3); got != "3 years" {
		t.Errorf("missing family: %q", got)
	}
}

func TestCatalogForFillsGapsFromEnglish(t *testing.T) {
	saved := catalogs["cs"]
	defer func() { catalogs["cs"] = saved }()
	catalogs["cs"] = Catalog{"common.save": "Uložit"}
	c := CatalogFor("cs")
	if c["common.save"] != "Uložit" || c["common.cancel"] != "Cancel" || len(c) != len(catalogs["en"]) {
		t.Errorf("merged catalog wrong: %d entries, save=%q cancel=%q", len(c), c["common.save"], c["common.cancel"])
	}
	if c := CatalogFor("en"); len(c) != len(catalogs["en"]) {
		t.Error("English catalog incomplete")
	}
}

func TestLanguagesList(t *testing.T) {
	for _, l := range Languages {
		if !IsSupported(l.Code) || l.Name == "" {
			t.Errorf("bad language entry %+v", l)
		}
	}
	if IsSupported("auto") || IsSupported("") || IsSupported("ja") {
		t.Error("IsSupported accepts what it must not")
	}
}
