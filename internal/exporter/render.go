// Package exporter writes one Markdown file per person into a folder chosen
// by the user, as context for AI agents. The output is deterministic (the
// same data give the same bytes) and always English. Derived metrics are
// computed here from the raw data at export time, like everywhere in Zygos.
package exporter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/heptau/zygos/internal/analysis"
	"github.com/heptau/zygos/internal/metrics"
	"github.com/heptau/zygos/internal/store"
)

// formatVersion is bumped when the layout of the files changes; all files
// are then rewritten.
const formatVersion = 5

// marker identifies files written by Zygos (it is in the frontmatter); the
// exporter never overwrites or deletes a file without it.
const marker = "generated_by: zygos"

// personData is everything a person's file is made of.
type personData struct {
	Person       store.Person
	Heights      []store.HeightLog
	Measurements []store.Measurement // assigned (auto or manual) only
	Devices      map[int64]store.Device
}

func render(d personData, loc *time.Location, formulaVersion string) []byte {
	p := d.Person
	rows := analysis.Build(p, d.Heights, d.Measurements, d.Devices, loc)

	var b bytes.Buffer
	frontmatter(&b, d, rows, formulaVersion)
	fmt.Fprintf(&b, "\n# %s\n\n", p.Name)
	fmt.Fprintf(&b, "Body measurements of %s from a smart scale. Weights are calibrated per scale; derived values are estimates "+
		"computed from the raw readings. See `AGENTS.md` in this folder for column meanings and caveats.\n\n", p.Name)
	currentState(&b, p.Sex, rows, formulaVersion)
	heightHistory(&b, d.Heights)
	measurementHistory(&b, rows)
	return b.Bytes()
}

// yamlString quotes a string for YAML (a JSON string is a valid YAML double-quoted scalar).
func yamlString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSpace(b.String())
}

func frontmatter(b *bytes.Buffer, d personData, rows []analysis.Row, formulaVersion string) {
	p := d.Person
	b.WriteString("---\n" + marker + "\n")
	fmt.Fprintf(b, "person: %s\nslug: %s\nsex: %s\nbirth_date: %s\n", yamlString(p.Name), yamlString(p.Slug), p.Sex, p.BirthDate)
	// The height at the latest measurement (not "today", which would change the file every day).
	if n := len(rows); n > 0 && rows[n-1].Height != nil {
		fmt.Fprintf(b, "current_height_cm: %s\ncurrent_height_source: %s\n", fixed(rows[n-1].Height.Cm, 1), rows[n-1].Height.Source)
	} else if n := len(d.Heights); n > 0 {
		last := d.Heights[0]
		for _, h := range d.Heights {
			if h.MeasuredAt > last.MeasuredAt {
				last = h
			}
		}
		fmt.Fprintf(b, "current_height_cm: %s\ncurrent_height_source: measured\n", fixed(last.HeightCm, 1))
	}
	fmt.Fprintf(b, "formula_version: %s\nformat_version: %d\n", yamlString(formulaVersion), formatVersion)
	if n := len(rows); n > 0 {
		fmt.Fprintf(b, "last_measurement: %s\n", rows[n-1].Local.Format(time.RFC3339))
	}
	fmt.Fprintf(b, "last_updated: %s\nmeasurement_count: %d\n---\n", lastUpdated(d).Format("2006-01-02T15:04:05Z"), len(rows))
}

// lastUpdated is the latest time anything of this person was recorded or changed.
func lastUpdated(d personData) time.Time {
	t := d.Person.UpdatedAt
	for _, m := range d.Measurements {
		for _, c := range []*time.Time{&m.ReceivedAt, m.AssignedAt} {
			if c != nil && c.After(t) {
				t = *c
			}
		}
	}
	return t.UTC()
}

func currentState(b *bytes.Buffer, sex string, rows []analysis.Row, formulaVersion string) {
	b.WriteString("## Current state\n\n")
	if len(rows) == 0 {
		b.WriteString("No measurements yet.\n\n")
		return
	}
	last := rows[len(rows)-1]
	fmt.Fprintf(b, "- Latest measurement: %s on %s\n", last.Local.Format("2006-01-02 15:04 -07:00"), last.Scale)
	fmt.Fprintf(b, "- Weight: %s\n", weightText(last))
	if last.Height != nil {
		fmt.Fprintf(b, "- Height used: %s cm (%s)\n", fixed(last.Height.Cm, 1), last.Height.Source)
	}
	if lo, hi, ok := metrics.ReferenceHeightBand(sex, last.Age); ok {
		text := fmt.Sprintf("- Usual height range for this age and sex (WHO, 3rd-97th percentile): %s-%s cm", fixed(lo, 0), fixed(hi, 0))
		if last.Height != nil && last.Height.Source == metrics.HeightMeasured { // an estimate follows the person's own curve, so it says nothing here
			if st, ok := metrics.HeightRangeStatus(sex, last.Age, last.Height.Cm); ok {
				text += "; the measured height is " + st + " it"
			}
		}
		b.WriteString(text + "\n")
	}
	line := func(label string, v *float64, dp int, unit string) {
		if v != nil {
			fmt.Fprintf(b, "- %s: %s%s\n", label, fixed(*v, dp), unit)
		}
	}
	r := last.Res
	line("BMI", r.BMI, 1, "")
	line("BMI-for-age percentile (WHO)", r.BMIPercentile, 0, "")
	line("Height-for-age percentile (WHO, measured height)", last.HeightPercentile, 0, "")
	line("Ideal weight", r.IdealWeightKg, 1, " kg")
	line("Body fat", r.BodyFatPct, 1, " %")
	line("Fat mass", r.BodyFatKg, 1, " kg")
	line("Lean body mass", r.LBMKg, 1, " kg")
	line("Skeletal muscle", r.MuscleKg, 1, " kg")
	line("Body water", r.WaterPct, 1, " %")
	line("Bone mass (rough estimate)", r.BoneKg, 1, " kg")
	line("Protein", r.ProteinPct, 1, " %")
	line("BMR", r.BMRKcal, 0, " kcal")
	if last.Height != nil && last.Height.Source == metrics.HeightEstimated {
		b.WriteString("- Note: the height is estimated, so BMI and body composition are indicative only.\n")
	}
	b.WriteString("\n### Trend\n\n")
	for _, days := range []int{30, 90} {
		trend(b, rows, days)
	}
	b.WriteString("\n")
}

// trend writes the change since the earliest measurement of the last `days` days before the latest one.
func trend(b *bytes.Buffer, rows []analysis.Row, days int) {
	last := rows[len(rows)-1]
	from := last.M.MeasuredAt.AddDate(0, 0, -days)
	var ref *analysis.Row
	for i := range rows[:len(rows)-1] {
		if !rows[i].M.MeasuredAt.Before(from) {
			ref = &rows[i]
			break
		}
	}
	if ref == nil {
		fmt.Fprintf(b, "- Last %d days: not enough data (no earlier measurement in that period)\n", days)
		return
	}
	parts := []string{fmt.Sprintf("weight %s kg (%s on %s)", signed(last.Weight-ref.Weight, 1), fixed(ref.Weight, 1), ref.Local.Format("2006-01-02"))}
	if last.Res.BodyFatPct != nil && ref.Res.BodyFatPct != nil {
		parts = append(parts, fmt.Sprintf("body fat %s %%", signed(*last.Res.BodyFatPct-*ref.Res.BodyFatPct, 1)))
	}
	if last.Res.MuscleKg != nil && ref.Res.MuscleKg != nil {
		parts = append(parts, fmt.Sprintf("muscle %s kg", signed(*last.Res.MuscleKg-*ref.Res.MuscleKg, 1)))
	}
	fmt.Fprintf(b, "- Last %d days: %s\n", days, strings.Join(parts, ", "))
}

func heightHistory(b *bytes.Buffer, heights []store.HeightLog) {
	b.WriteString("## Height history\n\n")
	if len(heights) == 0 {
		b.WriteString("No height records.\n\n")
		return
	}
	hs := append([]store.HeightLog(nil), heights...)
	sort.SliceStable(hs, func(i, j int) bool { return hs[i].MeasuredAt > hs[j].MeasuredAt })
	b.WriteString("| Date | Height (cm) |\n|---|---|\n")
	for _, h := range hs {
		fmt.Fprintf(b, "| %s | %s |\n", h.MeasuredAt, fixed(h.HeightCm, 1))
	}
	b.WriteString("\n")
}

var historyColumns = []string{
	"Date/time", "Scale", "Weight (kg)", "Impedance (Ω)", "Heart rate (bpm)", "Height (cm)", "Height percentile", "BMI", "BMI percentile",
	"Ideal weight (kg)", "Body fat (%)", "Fat mass (kg)", "Lean mass (kg)", "Muscle (kg)", "Muscle (%)", "Water (%)",
	"Bone (kg)", "Protein (%)", "BMR (kcal)", "Assignment", "Tags", "Note",
}

func measurementHistory(b *bytes.Buffer, rows []analysis.Row) {
	b.WriteString("## Measurement history\n\nNewest first. `-` = not measured or not computable.\n\n")
	if len(rows) == 0 {
		b.WriteString("No measurements yet.\n")
		return
	}
	b.WriteString("| " + strings.Join(historyColumns, " | ") + " |\n")
	b.WriteString("|" + strings.Repeat("---|", len(historyColumns)) + "\n")
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		height := "-"
		if r.Height != nil {
			height = fixed(r.Height.Cm, 1)
			if r.Height.Source == metrics.HeightEstimated {
				height = "~" + height
			}
		}
		cells := []string{
			r.Local.Format("2006-01-02 15:04 -07:00"), cell(r.Scale), weightCell(r), intCell(r.M.ImpedanceOhm), intCell(r.M.HeartRateBPM), height,
			opt(r.HeightPercentile, 0), opt(r.Res.BMI, 1), opt(r.Res.BMIPercentile, 0), opt(r.Res.IdealWeightKg, 1), opt(r.Res.BodyFatPct, 1), opt(r.Res.BodyFatKg, 1),
			opt(r.Res.LBMKg, 1), opt(r.Res.MuscleKg, 1), opt(r.Res.MusclePct, 1), opt(r.Res.WaterPct, 1), opt(r.Res.BoneKg, 1),
			opt(r.Res.ProteinPct, 1), opt(r.Res.BMRKcal, 0), r.M.Status, tagsCell(r.M.Tags), noteCell(r.M.Note),
		}
		b.WriteString("| " + strings.Join(cells, " | ") + " |\n")
	}
}

// weightCell is the corrected weight, followed by the raw one when calibration changed it.
func weightCell(r analysis.Row) string {
	w := trimZeros(fixed(r.Weight, 2))
	if math.Abs(r.Weight-r.M.WeightKg) < 0.005 {
		return w
	}
	return fmt.Sprintf("%s (raw %s)", w, trimZeros(fixed(r.M.WeightKg, 2)))
}

// weightText is the weight with its unit, for sentences: "80.7 kg (raw 81.2 kg)".
func weightText(r analysis.Row) string {
	w := trimZeros(fixed(r.Weight, 2)) + " kg"
	if math.Abs(r.Weight-r.M.WeightKg) < 0.005 {
		return w
	}
	return fmt.Sprintf("%s (raw %s kg)", w, trimZeros(fixed(r.M.WeightKg, 2)))
}

func cell(s string) string {
	return strings.NewReplacer("|", `\|`, "\n", " ", "\r", " ").Replace(s)
}

func intCell(v *int) string {
	if v == nil {
		return "-"
	}
	return strconv.Itoa(*v)
}

func opt(v *float64, dp int) string {
	if v == nil {
		return "-"
	}
	return fixed(*v, dp)
}

// fixed formats with dp decimals and never yields "-0.0".
func fixed(v float64, dp int) string {
	s := strconv.FormatFloat(v, 'f', dp, 64)
	if strings.Trim(s, "-0.") == "" {
		return strings.TrimPrefix(s, "-")
	}
	return s
}

func signed(v float64, dp int) string {
	s := fixed(v, dp)
	if v > 0 && !strings.HasPrefix(s, "-") && strings.Trim(s, "0.") != "" {
		return "+" + s
	}
	return s
}

func trimZeros(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// tagsCell lists the tags of a measurement, or "-".
func tagsCell(tags []string) string {
	if len(tags) == 0 {
		return "-"
	}
	return strings.Join(tags, ", ")
}

func noteCell(note string) string {
	if strings.TrimSpace(note) == "" {
		return "-"
	}
	return cell(note)
}
