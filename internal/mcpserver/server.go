// Package mcpserver is the Model Context Protocol server of Zygos
// (`zygos mcp`, over standard input and output). It lets an AI agent bring
// data from any source into Zygos: it can look at what is stored and add
// data in the import format, with a dry run first. It deliberately cannot
// change or delete anything that is already there.
package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heptau/zygos/internal/analysis"
	"github.com/heptau/zygos/internal/directory"
	"github.com/heptau/zygos/internal/importer"
	"github.com/heptau/zygos/internal/store"
)

const instructions = `Zygos stores body measurements (weight, impedance, height) of the people of a household, recorded by a smart scale.
Use this server to bring older data from any source into Zygos (an export of another app, a spreadsheet, notes, a photo of a display).
Workflow:
1. get_import_format: the JSON Schema and rules of the import document.
2. list_persons and get_measurements: see what exists, so that you add only what is missing and name existing people by their slug.
3. Convert the source into the import format.
4. import_data with dry_run true: check the report (errors, duplicates), fix the document if needed.
5. import_data with dry_run false.
Import only ever ADDS: existing persons are left unchanged, duplicates are skipped, nothing is overwritten or deleted.
Weights are raw kilograms as the scale showed them. Give every weighing a time with its zone, and a stable "ref" id per weighing if the source has one, so that importing twice does no harm.`

// maxMeasurements bounds one get_measurements answer.
const (
	defaultLimit = 200
	maxLimit     = 1000
)

// New creates the MCP server over a database. Times without a zone in the
// import and in date filters are read in loc.
func New(st *store.Store, version string, loc *time.Location) *mcp.Server {
	if loc == nil {
		loc = time.Local
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "zygos", Version: version}, &mcp.ServerOptions{Instructions: instructions})
	t := &tools{st: st, loc: loc}

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_import_format",
		Description: "The format of the import document for import_data: a JSON Schema, rules and an example. Read it before converting data.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, t.getImportFormat)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_persons",
		Description: "The people stored in Zygos (slug, name, sex, birth date, number of measurements and heights, first and last measurement) and how many measurements wait for an owner. Use the slug to refer to a person.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, t.listPersons)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_measurements",
		Description: "The measurements of one person, newest first, with the corrected weight and the derived metrics. Use it to see what is already stored before importing.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, t.getMeasurements)

	mcp.AddTool(s, &mcp.Tool{
		Name: "import_data",
		Description: "Adds persons, heights and measurements in the import format (see get_import_format). Only adds; never changes or deletes existing data. " +
			"Call with dry_run true first and check the report; then call with dry_run false. Entries with errors are reported and skipped.",
		InputSchema: importDataSchema(),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(false), IdempotentHint: true},
	}, t.importData)
	return s
}

func boolPtr(b bool) *bool { return &b }

// Run serves MCP on the transport until the client disconnects or ctx ends.
func Run(ctx context.Context, st *store.Store, version string, loc *time.Location, transport mcp.Transport) error {
	return New(st, version, loc).Run(ctx, transport)
}

type tools struct {
	st  *store.Store
	loc *time.Location
}

// --- get_import_format ----------------------------------------------------------------------

type formatInput struct{}

type formatOutput struct {
	Description string         `json:"description"`
	Rules       []string       `json:"rules"`
	Schema      map[string]any `json:"schema"`
	Example     map[string]any `json:"example"`
}

const exampleDoc = `{
  "format": "zygos-import", "version": 1,
  "persons": [{"slug": "kuba", "name": "Kuba", "sex": "M", "birth_date": "2015-04-02"}],
  "heights": [{"person": "kuba", "date": "2024-09-01", "height_cm": 132.5}],
  "measurements": [
    {"person": "kuba", "measured_at": "2024-09-01T07:30:00+02:00", "weight_kg": 28.4, "impedance_ohm": 612, "note": "from the OKOK app", "ref": "okok-2024-09-01-0730"},
    {"measured_at": "2024-09-02T07:31:00+02:00", "weight_kg": 70.1}
  ]
}`

func (t *tools) getImportFormat(context.Context, *mcp.CallToolRequest, formatInput) (*mcp.CallToolResult, formatOutput, error) {
	var out formatOutput
	if err := json.Unmarshal([]byte(importer.Schema()), &out.Schema); err != nil {
		return nil, out, err
	}
	if err := json.Unmarshal([]byte(exampleDoc), &out.Example); err != nil {
		return nil, out, err
	}
	out.Description = "Import document for import_data. A JSON object with optional arrays persons, heights and measurements."
	out.Rules = []string{
		"Import only adds data. Existing persons (same slug) are left unchanged; duplicates are skipped; an existing height of the same day with another value is an error; nothing is overwritten or deleted.",
		"Refer to people by slug (see list_persons). A new person needs slug, name, sex (M or F) and birth_date (YYYY-MM-DD); slug is lower-case letters, digits and dashes.",
		"A measurement with a person is stored as assigned to them. One without a person goes to the queue of unassigned measurements, where the user assigns it.",
		"weight_kg is the raw weight in kilograms as the scale showed it; imported measurements are not calibrated. impedance_ohm, impedance_high_ohm and heart_rate_bpm are optional.",
		"measured_at is RFC 3339 with the zone, like 2026-05-01T07:30:00+02:00. A time without a zone is read as the local time of the computer running Zygos.",
		"Give every weighing a unique, stable ref if the source has an id: importing the same ref again adds nothing. Without a ref, a measurement is also skipped as a duplicate if one of the same person (or an unowned one) exists within 1 minute and 0.05 kg.",
		"Unknown fields are rejected. Entries with errors are reported with the reason and skipped; the others are imported.",
		"Always call import_data with dry_run true first.",
	}
	return nil, out, nil
}

// --- list_persons ---------------------------------------------------------------------------

type listInput struct{}

func (t *tools) listPersons(ctx context.Context, _ *mcp.CallToolRequest, _ listInput) (*mcp.CallToolResult, directory.Report, error) {
	rep, err := directory.Load(ctx, t.st)
	return nil, rep, err
}

// --- get_measurements -----------------------------------------------------------------------

type measurementsInput struct {
	Person string `json:"person" jsonschema:"slug of the person, see list_persons"`
	From   string `json:"from,omitempty" jsonschema:"only measurements from this date or time on: YYYY-MM-DD or RFC 3339"`
	To     string `json:"to,omitempty" jsonschema:"only measurements up to this date (inclusive) or time: YYYY-MM-DD or RFC 3339"`
	Limit  int    `json:"limit,omitempty" jsonschema:"at most this many measurements, newest first (default 200, at most 1000)"`
}

type measurementOut struct {
	At            string   `json:"at"`
	Scale         string   `json:"scale"`
	WeightKg      float64  `json:"weight_kg"`
	RawWeightKg   float64  `json:"raw_weight_kg"`
	ImpedanceOhm  *int     `json:"impedance_ohm,omitempty"`
	HeartRate     *int     `json:"heart_rate_bpm,omitempty"`
	HeightCm      *float64 `json:"height_cm,omitempty"`
	HeightSource  string   `json:"height_source,omitempty"`
	BMI           *float64 `json:"bmi,omitempty"`
	BMIPercentile *float64 `json:"bmi_percentile,omitempty"`
	BodyFatPct    *float64 `json:"body_fat_pct,omitempty"`
	BodyFatKg     *float64 `json:"body_fat_kg,omitempty"`
	LeanMassKg    *float64 `json:"lean_mass_kg,omitempty"`
	MuscleKg      *float64 `json:"muscle_kg,omitempty"`
	WaterPct      *float64 `json:"water_pct,omitempty"`
	BoneKg        *float64 `json:"bone_kg,omitempty"`
	ProteinPct    *float64 `json:"protein_pct,omitempty"`
	BMRKcal       *float64 `json:"bmr_kcal,omitempty"`
	Assignment    string   `json:"assignment"`
	Note          string   `json:"note,omitempty"`
	Tags          []string `json:"tags,omitempty"`
}

type measurementsOutput struct {
	Person       string           `json:"person"`
	Total        int              `json:"total"` // matching the filter, before the limit
	Truncated    bool             `json:"truncated"`
	Measurements []measurementOut `json:"measurements"`
}

// bound parses a date (YYYY-MM-DD, in the local zone; for an upper bound the whole day counts) or an RFC 3339 time.
func (t *tools) bound(s string, upper bool) (*time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if d, err := time.ParseInLocation("2006-01-02", s, t.loc); err == nil {
		if upper {
			d = d.AddDate(0, 0, 1)
		}
		u := d.UTC()
		return &u, nil
	}
	if ts, err := time.Parse(time.RFC3339, s); err == nil {
		u := ts.UTC()
		if upper {
			u = u.Add(time.Millisecond) // the store's upper bound is exclusive
		}
		return &u, nil
	}
	return nil, fmt.Errorf("%q is not a date (YYYY-MM-DD) or an RFC 3339 time", s)
}

func (t *tools) getMeasurements(ctx context.Context, _ *mcp.CallToolRequest, in measurementsInput) (*mcp.CallToolResult, measurementsOutput, error) {
	var out measurementsOutput
	p, err := t.st.GetPersonBySlug(ctx, in.Person)
	if errors.Is(err, store.ErrNotFound) {
		return nil, out, fmt.Errorf("unknown person %q: use list_persons to see the slugs", in.Person)
	}
	if err != nil {
		return nil, out, err
	}
	from, err := t.bound(in.From, false)
	if err != nil {
		return nil, out, fmt.Errorf("from: %w", err)
	}
	to, err := t.bound(in.To, true)
	if err != nil {
		return nil, out, fmt.Errorf("to: %w", err)
	}
	limit := in.Limit
	switch {
	case limit <= 0:
		limit = defaultLimit
	case limit > maxLimit:
		limit = maxLimit
	}
	heights, err := t.st.ListHeights(ctx, p.ID)
	if err != nil {
		return nil, out, err
	}
	// Derived values depend on the whole history (the height estimate), so the
	// rows are built from all measurements and filtered afterwards.
	all, err := t.st.ListMeasurements(ctx, store.MeasurementFilter{PersonID: &p.ID, Statuses: []string{store.StatusAuto, store.StatusManual}, Asc: true})
	if err != nil {
		return nil, out, err
	}
	devs, err := t.st.ListDevices(ctx)
	if err != nil {
		return nil, out, err
	}
	devices := map[int64]store.Device{}
	for _, d := range devs {
		devices[d.ID] = d
	}
	rows := analysis.Build(p, heights, all, devices, t.loc)

	out.Person = p.Slug
	out.Measurements = []measurementOut{}
	for i := len(rows) - 1; i >= 0; i-- { // newest first
		r := rows[i]
		if (from != nil && r.M.MeasuredAt.Before(*from)) || (to != nil && !r.M.MeasuredAt.Before(*to)) {
			continue
		}
		out.Total++
		if len(out.Measurements) >= limit {
			out.Truncated = true
			continue
		}
		m := measurementOut{At: r.Local.Format(time.RFC3339), Scale: r.Scale, WeightKg: r.Weight, RawWeightKg: r.M.WeightKg,
			ImpedanceOhm: r.M.ImpedanceOhm, HeartRate: r.M.HeartRateBPM, Assignment: r.M.Status, Note: r.M.Note, Tags: r.M.Tags,
			BMI: r.Res.BMI, BMIPercentile: r.Res.BMIPercentile, BodyFatPct: r.Res.BodyFatPct, BodyFatKg: r.Res.BodyFatKg,
			LeanMassKg: r.Res.LBMKg, MuscleKg: r.Res.MuscleKg, WaterPct: r.Res.WaterPct, BoneKg: r.Res.BoneKg,
			ProteinPct: r.Res.ProteinPct, BMRKcal: r.Res.BMRKcal}
		if r.Height != nil {
			cm := r.Height.Cm
			m.HeightCm, m.HeightSource = &cm, string(r.Height.Source)
		}
		out.Measurements = append(out.Measurements, m)
	}
	return nil, out, nil
}

// --- import_data ----------------------------------------------------------------------------

type importInput struct {
	Payload json.RawMessage `json:"payload"`
	DryRun  bool            `json:"dry_run"`
}

// importDataSchema is the input schema of import_data: the official import
// format embedded as "payload", plus the required dry_run flag.
func importDataSchema() map[string]any {
	var payload map[string]any
	if err := json.Unmarshal([]byte(importer.Schema()), &payload); err != nil {
		panic(err) // the schema is a constant; a test parses it
	}
	delete(payload, "$schema")
	delete(payload, "$id")
	payload["description"] = "The import document (see get_import_format). " + fmt.Sprint(payload["description"])
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"payload", "dry_run"},
		"properties": map[string]any{
			"payload": payload,
			"dry_run": map[string]any{
				"type":        "boolean",
				"description": "true: only report what would happen and store nothing (do this first); false: import for real.",
			},
		},
	}
}

func (t *tools) importData(ctx context.Context, _ *mcp.CallToolRequest, in importInput) (*mcp.CallToolResult, *importer.Result, error) {
	p, err := importer.ParseJSON(bytes.NewReader(in.Payload))
	if err != nil {
		return nil, nil, fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "importer: "))
	}
	res, err := importer.Import(ctx, t.st, p, importer.Options{DryRun: in.DryRun, Location: t.loc, Origin: importer.OriginMCP})
	if err != nil {
		return nil, nil, fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "importer: "))
	}
	return nil, res, nil
}
