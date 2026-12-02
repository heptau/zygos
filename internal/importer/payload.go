// Package importer brings measurements, heights and persons from any source
// into Zygos. Zygos reads one documented format (JSON, or CSV for a single
// person's measurements); converting a source into it is left to the user or
// an AI agent. The importer only adds data: it never changes or deletes what
// is already stored.
package importer

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Format and Version identify the import format.
const (
	Format  = "zygos-import"
	Version = 1
)

// MaxItems bounds one payload (persons + heights + measurements).
const MaxItems = 100000

// Payload is the import document.
type Payload struct {
	Format       string          `json:"format,omitempty"`
	Version      int             `json:"version,omitempty"`
	Persons      []PersonIn      `json:"persons,omitempty"`
	Heights      []HeightIn      `json:"heights,omitempty"`
	Measurements []MeasurementIn `json:"measurements,omitempty"`
}

// PersonIn describes a person to create. A person whose slug already exists
// is left as it is.
type PersonIn struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Sex         string   `json:"sex"`                    // "M" or "F"
	BirthDate   string   `json:"birth_date"`             // YYYY-MM-DD
	ToleranceKg *float64 `json:"tolerance_kg,omitempty"` // default 2.5
}

// HeightIn is a measured height of a person.
type HeightIn struct {
	Person   string   `json:"person"` // slug
	Date     string   `json:"date"`   // YYYY-MM-DD
	HeightCm *float64 `json:"height_cm"`
}

// MeasurementIn is a weighing. Weight is the raw value in kg; imported
// measurements are not calibrated.
type MeasurementIn struct {
	Person           string   `json:"person,omitempty"` // slug; empty = goes to the queue of unassigned measurements
	MeasuredAt       string   `json:"measured_at"`      // RFC 3339; without a zone it is the local time of this computer
	WeightKg         *float64 `json:"weight_kg"`
	ImpedanceOhm     *int     `json:"impedance_ohm,omitempty"`
	ImpedanceHighOhm *int     `json:"impedance_high_ohm,omitempty"`
	HeartRateBPM     *int     `json:"heart_rate_bpm,omitempty"`
	Note             string   `json:"note,omitempty"`
	Tags             []string `json:"tags,omitempty"` // context of the weighing, from a fixed list (see the schema)
	Ref              string   `json:"ref,omitempty"`  // your own unique id; importing the same ref twice adds it once
}

func (p *Payload) items() int { return len(p.Persons) + len(p.Heights) + len(p.Measurements) }

func (p *Payload) check() error {
	if p.Format != "" && p.Format != Format {
		return fmt.Errorf("importer: format %q, expected %q", p.Format, Format)
	}
	if p.Version != 0 && p.Version != Version {
		return fmt.Errorf("importer: version %d is not supported (this is version %d)", p.Version, Version)
	}
	if p.items() == 0 {
		return errors.New("importer: nothing to import")
	}
	if p.items() > MaxItems {
		return fmt.Errorf("importer: %d items, at most %d per import", p.items(), MaxItems)
	}
	return nil
}

// ParseJSON reads an import document. Unknown fields are an error, so that a
// misspelled field is noticed instead of silently ignored.
func ParseJSON(r io.Reader) (*Payload, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var p Payload
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("importer: invalid JSON: %w", err)
	}
	if dec.More() {
		return nil, errors.New("importer: invalid JSON: more than one document")
	}
	if err := p.check(); err != nil {
		return nil, err
	}
	return &p, nil
}

// csvColumns are the accepted CSV columns; measured_at and weight_kg are required.
var csvColumns = map[string]bool{
	"measured_at": true, "weight_kg": true, "impedance_ohm": true, "impedance_high_ohm": true,
	"heart_rate_bpm": true, "note": true, "tags": true, "ref": true, "person": true,
}

// ParseCSV reads measurements from CSV with a header row (see csvColumns).
// The separator is a comma or, for spreadsheets of countries with decimal
// commas, a semicolon (then "82,4" is read as 82.4). defaultPerson is the
// slug used for rows without a person column or value.
func ParseCSV(r io.Reader, defaultPerson string) (*Payload, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("importer: read CSV: %w", err)
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")) // BOM written by spreadsheets
	firstLine, _, _ := strings.Cut(string(raw), "\n")
	semicolon := strings.Count(firstLine, ";") > strings.Count(firstLine, ",")

	cr := csv.NewReader(bytes.NewReader(raw))
	if semicolon {
		cr.Comma = ';'
	}
	cr.TrimLeadingSpace = true
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("importer: invalid CSV: %w", err)
	}
	if len(rows) < 2 {
		return nil, errors.New("importer: CSV needs a header row and at least one data row")
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		h = strings.ToLower(strings.TrimSpace(h))
		if !csvColumns[h] {
			return nil, fmt.Errorf("importer: CSV column %q is not known (known: measured_at, weight_kg, impedance_ohm, impedance_high_ohm, heart_rate_bpm, note, tags, ref, person)", h)
		}
		if _, dup := col[h]; dup {
			return nil, fmt.Errorf("importer: CSV column %q appears twice", h)
		}
		col[h] = i
	}
	for _, need := range []string{"measured_at", "weight_kg"} {
		if _, ok := col[need]; !ok {
			return nil, fmt.Errorf("importer: CSV has no %q column", need)
		}
	}

	p := &Payload{}
	for n, row := range rows[1:] {
		line := n + 2
		cell := func(name string) string {
			if i, ok := col[name]; ok && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		m := MeasurementIn{Person: defaultPerson, MeasuredAt: cell("measured_at"), Note: cell("note"), Ref: cell("ref"), Tags: splitTagCell(cell("tags"))}
		if v := cell("person"); v != "" {
			m.Person = v
		}
		var err error
		if m.WeightKg, err = csvFloat(cell("weight_kg"), semicolon); err != nil {
			return nil, fmt.Errorf("importer: CSV line %d: weight_kg: %w", line, err)
		}
		if m.ImpedanceOhm, err = csvInt(cell("impedance_ohm")); err != nil {
			return nil, fmt.Errorf("importer: CSV line %d: impedance_ohm: %w", line, err)
		}
		if m.ImpedanceHighOhm, err = csvInt(cell("impedance_high_ohm")); err != nil {
			return nil, fmt.Errorf("importer: CSV line %d: impedance_high_ohm: %w", line, err)
		}
		if m.HeartRateBPM, err = csvInt(cell("heart_rate_bpm")); err != nil {
			return nil, fmt.Errorf("importer: CSV line %d: heart_rate_bpm: %w", line, err)
		}
		p.Measurements = append(p.Measurements, m)
	}
	if err := p.check(); err != nil {
		return nil, err
	}
	return p, nil
}

func csvFloat(s string, decimalComma bool) (*float64, error) {
	if s == "" {
		return nil, nil
	}
	if decimalComma {
		s = strings.ReplaceAll(s, ",", ".")
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil, fmt.Errorf("%q is not a number", s)
	}
	return &v, nil
}

func csvInt(s string) (*int, error) {
	if s == "" {
		return nil, nil
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return nil, fmt.Errorf("%q is not a whole number", s)
	}
	return &v, nil
}

// DetectFormat resolves "auto" (or empty) to "okok", "json" or "csv"; other values are returned as they are.
func DetectFormat(raw []byte, format string) string {
	if format != "" && format != "auto" {
		return format
	}
	format = "csv"
	if IsXLSX(raw) {
		format = "okok"
	}
	for _, b := range raw {
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
			continue
		}
		if b == '{' {
			format = "json"
		}
		break
	}
	return format
}

// OriginOf is the origin of a document of the given (possibly "auto") format.
func OriginOf(raw []byte, format string) string {
	switch DetectFormat(raw, format) {
	case "okok":
		return OriginOKOK
	case "json":
		return OriginJSON
	}
	return OriginCSV
}

// Parse reads an import document of the given format: "json", "csv", "okok"
// (the .xlsx history export of the OKOK app), or "auto" (an .xlsx file is
// OKOK; JSON if the first non-blank character is '{', else CSV).
// defaultPerson is the slug CSV rows without a person belong to.
func Parse(raw []byte, format, defaultPerson string) (*Payload, error) {
	format = DetectFormat(raw, format)
	switch format {
	case "json":
		return ParseJSON(bytes.NewReader(raw))
	case "csv":
		return ParseCSV(bytes.NewReader(raw), defaultPerson)
	case "okok":
		p, _, err := ParseOKOK(raw, defaultPerson)
		return p, err
	}
	return nil, fmt.Errorf("importer: unknown format %q (auto, json, csv or okok)", format)
}

// splitTagCell reads the tags of a CSV cell: separated by | , ; or spaces.
func splitTagCell(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == '|' || r == ',' || r == ';' || r == ' ' })
}
