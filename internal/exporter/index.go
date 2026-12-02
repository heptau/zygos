package exporter

import (
	"bytes"
	"fmt"
	"time"

	"github.com/heptau/zygos/internal/store"
)

// indexFile is the overview of the whole household written next to the person
// files, so an agent can answer "who has not been weighed this week?" without
// opening every file.
const indexFile = "INDEX.md"

// renderIndex lists every person with the time of the last measurement and
// the number of measurements. It holds nothing that changes with the clock
// (no ages, no "days ago"), so it is rewritten only when the data change.
func renderIndex(persons []store.Person, stats map[int64]store.PersonStats, loc *time.Location, formulaVersion string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s\nformat_version: %d\nformula_version: %s\npersons: %d\n---\n\n", marker, formatVersion, yamlString(formulaVersion), len(persons))
	b.WriteString("# Household overview\n\n")
	b.WriteString("One row per person: the file with the details, and when that person was last weighed. Compare `Last measurement` with the current " +
		"date to find out who has not been weighed lately. See `AGENTS.md` in this folder for the meaning of the values.\n\n")
	if len(persons) == 0 {
		b.WriteString("No persons yet.\n")
		return b.Bytes()
	}
	b.WriteString("| Person | File | Sex | Birth date | Last measurement | Measurements |\n|---|---|---|---|---|---|\n")
	for _, p := range persons {
		s := stats[p.ID]
		last := "-"
		if s.LastAt != nil {
			last = s.LastAt.In(loc).Format(time.RFC3339)
		}
		fmt.Fprintf(&b, "| %s | [%s.md](%s.md) | %s | %s | %s | %d |\n", cell(p.Name), p.Slug, p.Slug, p.Sex, p.BirthDate, last, s.Measurements)
	}
	return b.Bytes()
}
