package mcpserver

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heptau/zygos/internal/importer"
	"github.com/heptau/zygos/internal/store"
)

var cest = time.FixedZone("CEST", 2*3600)

// connect starts the server over an in-memory transport and returns a client session.
func connect(t *testing.T) (*mcp.ClientSession, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "scale.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	serverT, clientT := mcp.NewInMemoryTransports()
	srv := New(st, "test", cest)
	if _, err := srv.Connect(ctx, serverT, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
	cs, err := client.Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, st
}

// call invokes a tool and decodes its structured result into out (when not nil); it returns the result.
func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, out any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", name, err)
	}
	if out != nil && !res.IsError {
		raw, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s: decoding %s: %v", name, raw, err)
		}
	}
	return res
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

const household = `{
  "persons": [
    {"slug": "jan", "name": "Jan", "sex": "M", "birth_date": "1985-03-02"},
    {"slug": "kuba", "name": "Kuba", "sex": "M", "birth_date": "2015-04-02"}],
  "heights": [{"person": "jan", "date": "2024-01-10", "height_cm": 180}, {"person": "kuba", "date": "2025-09-01", "height_cm": 138}],
  "measurements": [
    {"person": "jan", "measured_at": "2026-03-01T08:30:00+02:00", "weight_kg": 82.4, "impedance_ohm": 520, "ref": "a"},
    {"person": "jan", "measured_at": "2026-04-01T08:30:00+02:00", "weight_kg": 81.0, "impedance_ohm": 515, "ref": "b"},
    {"person": "jan", "measured_at": "2026-05-01T07:30:00+02:00", "weight_kg": 81.2, "impedance_ohm": 500, "heart_rate_bpm": 62, "ref": "c"},
    {"person": "kuba", "measured_at": "2026-05-01T07:00:00+02:00", "weight_kg": 34.0, "ref": "d"},
    {"measured_at": "2026-05-02T07:00:00+02:00", "weight_kg": 95.0}]
}`

func importHousehold(t *testing.T, cs *mcp.ClientSession) {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal([]byte(household), &payload); err != nil {
		t.Fatal(err)
	}
	var res importer.Result
	if r := call(t, cs, "import_data", map[string]any{"payload": payload, "dry_run": false}, &res); r.IsError || res.MeasurementsCreated != 5 {
		t.Fatalf("seed import failed: %s %+v", text(r), res)
	}
}

func TestToolsAndTheirSchemas(t *testing.T) {
	cs, _ := connect(t)
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*mcp.Tool{}
	for _, tool := range list.Tools {
		got[tool.Name] = tool
	}
	for _, want := range []string{"get_import_format", "list_persons", "get_measurements", "import_data"} {
		if got[want] == nil || got[want].Description == "" {
			t.Errorf("tool %q missing or undescribed", want)
		}
	}
	// The server cannot change or delete what exists: no tool offers it.
	for name := range got {
		for _, bad := range []string{"delete", "remove", "update", "edit", "set_", "assign", "clear"} {
			if strings.Contains(name, bad) {
				t.Errorf("tool %q suggests a destructive or editing action", name)
			}
		}
	}
	if len(got) != 4 {
		t.Errorf("%d tools, want exactly 4", len(got))
	}
	for _, name := range []string{"get_import_format", "list_persons", "get_measurements"} {
		if got[name].Annotations == nil || !got[name].Annotations.ReadOnlyHint {
			t.Errorf("%s must be marked read-only", name)
		}
	}
	// import_data carries the real import schema and requires dry_run.
	raw, _ := json.Marshal(got["import_data"].InputSchema)
	for _, want := range []string{`"dry_run"`, `"payload"`, `"measured_at"`, `"weight_kg"`, `"required":["payload","dry_run"]`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("import_data schema lacks %s", want)
		}
	}
	if strings.Contains(string(raw), `"$schema"`) || strings.Contains(string(raw), `"$id"`) {
		t.Error("the embedded schema must not carry its own $schema/$id")
	}
	if !strings.Contains(cs.InitializeResult().Instructions, "dry_run") {
		t.Error("the server instructions must explain the workflow")
	}
}

func TestGetImportFormat(t *testing.T) {
	cs, _ := connect(t)
	var out formatOutput
	if r := call(t, cs, "get_import_format", nil, &out); r.IsError {
		t.Fatal(text(r))
	}
	if out.Schema["title"] != "Zygos import" || len(out.Rules) < 5 || out.Example["format"] != "zygos-import" {
		t.Errorf("%+v", out)
	}
	// The example in the tool answer is valid: it parses and imports without a single error.
	raw, _ := json.Marshal(out.Example)
	p, err := importer.ParseJSON(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("example does not parse: %v", err)
	}
	st, _ := store.Open(filepath.Join(t.TempDir(), "x.db"))
	defer st.Close()
	res, err := importer.Import(context.Background(), st, p, importer.Options{Location: cest})
	if err != nil || res.Errors != 0 || res.MeasurementsCreated != 2 {
		t.Errorf("example import: %+v %v", res, err)
	}
}

func TestImportDryRunThenReal(t *testing.T) {
	cs, st := connect(t)
	var payload map[string]any
	_ = json.Unmarshal([]byte(household), &payload)

	var dry importer.Result
	call(t, cs, "import_data", map[string]any{"payload": payload, "dry_run": true}, &dry)
	if !dry.DryRun || dry.PersonsCreated != 2 || dry.MeasurementsCreated != 5 || dry.MeasurementsUnassigned != 1 {
		t.Fatalf("dry run: %+v", dry)
	}
	if ps, _ := st.ListPersons(context.Background()); len(ps) != 0 {
		t.Fatal("a dry run stored something")
	}

	var real importer.Result
	call(t, cs, "import_data", map[string]any{"payload": payload, "dry_run": false}, &real)
	if real.DryRun || real.MeasurementsCreated != 5 {
		t.Fatalf("real run: %+v", real)
	}
	// Importing again changes nothing: it is idempotent.
	var again importer.Result
	call(t, cs, "import_data", map[string]any{"payload": payload, "dry_run": false}, &again)
	if again.MeasurementsCreated != 0 || again.PersonsCreated != 0 || again.PersonsExisting != 2 || again.MeasurementsDuplicate != 5 {
		t.Errorf("second import: %+v", again)
	}
	ms, _ := st.ListMeasurements(context.Background(), store.MeasurementFilter{})
	if len(ms) != 5 {
		t.Errorf("stored %d", len(ms))
	}
}

func TestImportRejectsBadInput(t *testing.T) {
	cs, _ := connect(t)
	// Schema violations never reach the importer: dry_run is required, unknown fields are refused.
	for name, args := range map[string]map[string]any{
		"no dry_run":     {"payload": map[string]any{"measurements": []any{map[string]any{"measured_at": "2026-05-01T07:30:00Z", "weight_kg": 80}}}},
		"no payload":     {"dry_run": true},
		"unknown field":  {"payload": map[string]any{"measurements": []any{map[string]any{"measured_at": "2026-05-01T07:30:00Z", "weight_kg": 80, "kg": 1}}}, "dry_run": true},
		"wrong format":   {"payload": map[string]any{"format": "other", "measurements": []any{}}, "dry_run": true},
		"dry_run string": {"payload": map[string]any{"measurements": []any{}}, "dry_run": "yes"},
	} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "import_data", Arguments: args})
		if err == nil && !res.IsError {
			t.Errorf("%s: accepted", name)
		}
	}
	// An empty document is refused by the schema (at least one of the three arrays is required), with a readable reason.
	res := call(t, cs, "import_data", map[string]any{"payload": map[string]any{}, "dry_run": true}, nil)
	if !res.IsError || !strings.Contains(text(res), "measurements") {
		t.Errorf("empty payload: error=%v %q", res.IsError, text(res))
	}
	// An empty array passes the schema and the importer says why it is no import.
	res = call(t, cs, "import_data", map[string]any{"payload": map[string]any{"measurements": []any{}}, "dry_run": true}, nil)
	if !res.IsError || !strings.Contains(text(res), "nothing to import") {
		t.Errorf("empty array: error=%v %q", res.IsError, text(res))
	}
	// Entries with errors are part of the report, not a failed call.
	var rep importer.Result
	r := call(t, cs, "import_data", map[string]any{"payload": map[string]any{"measurements": []any{
		map[string]any{"measured_at": "not a time", "weight_kg": 80},
		map[string]any{"measured_at": "2026-05-01T07:30:00Z", "weight_kg": 80}}}, "dry_run": true}, &rep)
	if r.IsError || rep.Errors != 1 || rep.MeasurementsCreated != 1 || len(rep.Items) != 1 || !strings.Contains(rep.Items[0].Message, "measured_at") {
		t.Errorf("per-entry errors: %s %+v", text(r), rep)
	}
}

func TestListPersons(t *testing.T) {
	cs, _ := connect(t)
	var empty struct {
		Persons []map[string]any `json:"persons"`
		Queue   int              `json:"unassigned_measurements"`
	}
	call(t, cs, "list_persons", nil, &empty)
	if empty.Persons == nil || len(empty.Persons) != 0 {
		t.Errorf("empty list must be [], got %v", empty.Persons)
	}
	importHousehold(t, cs)
	var out struct {
		Persons []struct {
			Slug         string  `json:"slug"`
			Measurements int     `json:"measurements"`
			Heights      int     `json:"heights"`
			First        *string `json:"first_measurement"`
			Last         *string `json:"last_measurement"`
		} `json:"persons"`
		Queue int `json:"unassigned_measurements"`
	}
	call(t, cs, "list_persons", nil, &out)
	if len(out.Persons) != 2 || out.Queue != 1 {
		t.Fatalf("%+v", out)
	}
	jan := out.Persons[0]
	if jan.Slug != "jan" || jan.Measurements != 3 || jan.Heights != 1 || jan.First == nil || !strings.HasPrefix(*jan.First, "2026-03-01") || !strings.HasPrefix(*jan.Last, "2026-05-01") {
		t.Errorf("jan: %+v", jan)
	}
}

func TestGetMeasurements(t *testing.T) {
	cs, st := connect(t)
	importHousehold(t, cs)
	get := func(args map[string]any) (measurementsOutput, *mcp.CallToolResult) {
		var out measurementsOutput
		r := call(t, cs, "get_measurements", args, &out)
		return out, r
	}

	out, r := get(map[string]any{"person": "jan"})
	if r.IsError || out.Total != 3 || out.Truncated || len(out.Measurements) != 3 || out.Person != "jan" {
		t.Fatalf("all: %s %+v", text(r), out)
	}
	m := out.Measurements[0] // newest first
	if m.At != "2026-05-01T07:30:00+02:00" || m.WeightKg != 81.2 || m.RawWeightKg != 81.2 || m.Scale != "import (AI agent)" || m.Assignment != "manual" ||
		m.ImpedanceOhm == nil || *m.ImpedanceOhm != 500 || m.HeartRate == nil || *m.HeartRate != 62 {
		t.Errorf("newest: %+v", m)
	}
	if m.BMI == nil || m.BodyFatPct == nil || m.MuscleKg == nil || m.HeightCm == nil || m.HeightSource != "estimated" || m.BMRKcal == nil {
		t.Errorf("derived values missing: %+v", m)
	}
	if out.Measurements[2].At >= out.Measurements[0].At {
		t.Error("not newest first")
	}

	// Filters: dates are local days, the upper bound includes its whole day.
	if o, _ := get(map[string]any{"person": "jan", "from": "2026-04-01", "to": "2026-04-01"}); o.Total != 1 || o.Measurements[0].WeightKg != 81.0 {
		t.Errorf("one day: %+v", o)
	}
	if o, _ := get(map[string]any{"person": "jan", "from": "2026-03-15"}); o.Total != 2 {
		t.Errorf("from: %+v", o)
	}
	if o, _ := get(map[string]any{"person": "jan", "to": "2026-03-31T23:59:59+02:00"}); o.Total != 1 {
		t.Errorf("to as time: %+v", o)
	}
	// Limit: the newest ones, and the total says how many matched.
	if o, _ := get(map[string]any{"person": "jan", "limit": 2}); o.Total != 3 || !o.Truncated || len(o.Measurements) != 2 || o.Measurements[0].WeightKg != 81.2 {
		t.Errorf("limit: %+v", o)
	}
	// Errors are tool errors with a hint.
	if _, r := get(map[string]any{"person": "nobody"}); !r.IsError || !strings.Contains(text(r), "list_persons") {
		t.Errorf("unknown person: %v %q", r.IsError, text(r))
	}
	if _, r := get(map[string]any{"person": "jan", "from": "yesterday"}); !r.IsError || !strings.Contains(text(r), "from") {
		t.Errorf("bad date: %v %q", r.IsError, text(r))
	}

	// Corrected weights come from the calibration of the scale; ignored and unassigned measurements are not listed.
	d, _, _ := st.TouchDevice(context.Background(), "okok", "bath", "Bathroom", time.Now())
	_ = st.UpdateDeviceCalibration(context.Background(), d.ID, -0.5, 1)
	p, _ := st.GetPersonBySlug(context.Background(), "jan")
	_, err := st.InsertMeasurement(context.Background(), store.Measurement{MeasuredAt: time.Date(2026, 5, 3, 5, 0, 0, 0, time.UTC), Source: store.SourceBLE, DeviceID: &d.ID,
		WeightKg: 81.9, PersonID: &p.ID, Status: store.StatusAuto})
	if err != nil {
		t.Fatal(err)
	}
	out, _ = get(map[string]any{"person": "jan", "limit": 1})
	if got := out.Measurements[0]; got.Scale != "Bathroom" || got.RawWeightKg != 81.9 || got.WeightKg < 81.39 || got.WeightKg > 81.41 || got.Assignment != "auto" {
		t.Errorf("calibrated: %+v", got)
	}
	if o, _ := get(map[string]any{"person": "kuba"}); o.Total != 1 {
		t.Errorf("kuba: %+v", o)
	}
}

// The server never changes existing data, whatever an agent sends.
func TestExistingDataSurvivesAnImport(t *testing.T) {
	cs, st := connect(t)
	importHousehold(t, cs)
	ctx := context.Background()
	jan, _ := st.GetPersonBySlug(ctx, "jan")
	before, _ := st.ListMeasurements(ctx, store.MeasurementFilter{PersonID: &jan.ID, Asc: true})

	hostile := map[string]any{"persons": []any{map[string]any{"slug": "jan", "name": "Renamed", "sex": "F", "birth_date": "2000-01-01"}},
		"heights":      []any{map[string]any{"person": "jan", "date": "2024-01-10", "height_cm": 150}},
		"measurements": []any{map[string]any{"person": "jan", "measured_at": "2026-05-01T07:30:00+02:00", "weight_kg": 60, "ref": "c"}}}
	var res importer.Result
	call(t, cs, "import_data", map[string]any{"payload": hostile, "dry_run": false}, &res)
	if res.PersonsExisting != 1 || res.Errors != 1 || res.MeasurementsDuplicate != 1 || res.MeasurementsCreated != 0 {
		t.Errorf("%+v", res)
	}
	jan2, _ := st.GetPersonBySlug(ctx, "jan")
	after, _ := st.ListMeasurements(ctx, store.MeasurementFilter{PersonID: &jan.ID, Asc: true})
	hs, _ := st.ListHeights(ctx, jan.ID)
	if jan2.Name != "Jan" || jan2.Sex != "M" || len(after) != len(before) || after[2].WeightKg != before[2].WeightKg || hs[0].HeightCm != 180 {
		t.Errorf("existing data changed: %+v %v %v", jan2, after, hs)
	}
}
