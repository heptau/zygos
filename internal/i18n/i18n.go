// Package i18n holds the translation catalogs of the Zygos GUI and the rules
// to use them. Only the GUI is translated: the CLI, the MCP server and the
// Markdown export are always English.
//
// A catalog is a flat map of dot-namespaced keys to templates with
// "{name}" placeholders. A key with plural forms has the sub-keys ".one",
// ".few" and ".other" (see pluralForm); ".other" is always required. To add
// a language: add a locales/<code>.json file, an entry in Languages and its
// plural rule in pluralForm; the tests then check that it is complete.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

//go:embed locales/*.json
var localesFS embed.FS

// Catalog maps keys to templates.
type Catalog map[string]string

// Language is a language the GUI is available in.
type Language struct {
	Code string `json:"code"` // "en"
	Name string `json:"name"` // its own name, shown in the language picker
}

// Languages lists the supported languages; English is first as it is the
// fallback (a key missing in another language shows its English text).
var Languages = []Language{
	{"en", "English"},
	{"cs", "Čeština"},
	{"es", "Español"},
	{"de", "Deutsch"},
	{"pt", "Português"},
	{"fr", "Français"},
	{"it", "Italiano"},
	{"pl", "Polski"},
	{"nl", "Nederlands"},
}

const (
	// DefaultLanguage is used when nothing better can be determined.
	DefaultLanguage = "en"
	// Auto is the language preference "follow the system".
	Auto = "auto"
	// SettingKey is the key of the language preference in the settings table.
	SettingKey = "language"
)

var catalogs = map[string]Catalog{}

func init() {
	for _, l := range Languages {
		data, err := localesFS.ReadFile("locales/" + l.Code + ".json")
		if err != nil {
			panic("i18n: missing locale file for " + l.Code + ": " + err.Error())
		}
		var c Catalog
		if err := json.Unmarshal(data, &c); err != nil {
			panic("i18n: invalid locale file for " + l.Code + ": " + err.Error())
		}
		catalogs[l.Code] = c
	}
}

// IsSupported reports whether code is the code of a language (not "auto").
func IsSupported(code string) bool {
	_, ok := catalogs[code]
	return ok
}

// Resolve returns the language to use: the stored preference if it names a
// supported language, otherwise the first of the system's preferred language
// tags (like "cs-CZ", as in navigator.languages) whose base language is
// supported, otherwise DefaultLanguage.
func Resolve(pref string, system ...string) string {
	if IsSupported(pref) {
		return pref
	}
	for _, tag := range system {
		base := strings.ToLower(tag)
		if i := strings.IndexAny(base, "-_"); i >= 0 {
			base = base[:i]
		}
		if IsSupported(base) {
			return base
		}
	}
	return DefaultLanguage
}

// CatalogFor returns the complete catalog of a language for the frontend:
// English with the language's own entries on top, so nothing is ever missing.
func CatalogFor(lang string) Catalog {
	out := make(Catalog, len(catalogs[DefaultLanguage]))
	for k, v := range catalogs[DefaultLanguage] {
		out[k] = v
	}
	if lang != DefaultLanguage {
		for k, v := range catalogs[lang] {
			out[k] = v
		}
	}
	return out
}

// lookup returns the template of key in lang, else in English, else the key
// itself: a visible wrong string is easier to notice than a blank label.
func lookup(lang, key string) string {
	if v, ok := catalogs[lang][key]; ok {
		return v
	}
	if v, ok := catalogs[DefaultLanguage][key]; ok {
		return v
	}
	return key
}

var placeholderRE = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// interpolate fills "{name}" placeholders in one pass (a value containing
// braces is not expanded again); unknown placeholders are left as they are.
func interpolate(s string, vars map[string]string) string {
	if len(vars) == 0 {
		return s
	}
	return placeholderRE.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := vars[m[1:len(m)-1]]; ok {
			return v
		}
		return m
	})
}

// placeholders returns the sorted distinct placeholder names of a template.
func placeholders(s string) []string {
	seen := map[string]bool{}
	for _, m := range placeholderRE.FindAllStringSubmatch(s, -1) {
		seen[m[1]] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func vars(kv []any) map[string]string {
	m := make(map[string]string, len(kv)/2+1)
	for i := 0; i+1 < len(kv); i += 2 {
		name, _ := kv[i].(string)
		m[name] = fmt.Sprint(kv[i+1])
	}
	return m
}

// T translates key into lang and fills its placeholders from name/value
// pairs: T("cs", "person.delete_confirm", "name", "Jan").
func T(lang, key string, kv ...any) string {
	return interpolate(lookup(lang, key), vars(kv))
}

// Tn translates a key with plural forms for the count n (non-negative
// integers only): it picks key+".one", ".few" or ".other" by the plural rule
// of lang (falling back to ".other") and fills "{n}" as well as the given pairs.
func Tn(lang, key string, n int, kv ...any) string {
	v := vars(kv)
	v["n"] = strconv.Itoa(n)
	tmpl, ok := catalogs[lang][key+"."+pluralForm(lang, n)]
	if !ok { // the language lacks this form (or the whole key): ".other", through English if need be
		tmpl = lookup(lang, key+".other")
	}
	return interpolate(tmpl, v)
}

// pluralForms are the forms a language needs for whole numbers (CLDR).
func pluralForms(lang string) []string {
	if lang == "cs" || lang == "pl" {
		return []string{"one", "few", "other"}
	}
	return []string{"one", "other"}
}

// pluralForm returns the CLDR plural category of a whole number: Czech has
// one (1), few (2-4) and other (0, 5 and more); Polish one (1), few (2-4 but not
// 12-14, 22-24, ...) and other (the CLDR "many" is folded into "other", which has
// the same text for whole numbers); French one (0 and 1) and other; the rest
// (English, Spanish, German, Portuguese, Italian, Dutch) one (1) and other.
func pluralForm(lang string, n int) string {
	switch lang {
	case "pl":
		switch {
		case n == 1:
			return "one"
		case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
			return "few"
		}
		return "other"
	case "fr":
		if n == 0 || n == 1 {
			return "one"
		}
		return "other"
	}
	if lang == "cs" {
		switch {
		case n == 1:
			return "one"
		case n >= 2 && n <= 4:
			return "few"
		}
		return "other"
	}
	if n == 1 {
		return "one"
	}
	return "other"
}
