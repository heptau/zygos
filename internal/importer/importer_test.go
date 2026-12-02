package importer

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/heptau/zygos/internal/store"
)

var ctx = context.Background()

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "scale.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func parse(t *testing.T, doc string) *Payload {
	t.Helper()
	p, err := ParseJSON(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("parse: %v\n%s", err, doc)
	}
	return p
}

func do(t *testing.T, st *store.Store, doc string, opt Options) *Result {
	t.Helper()
	if opt.Location == nil {
		opt.Location = time.UTC
	}
	res, err := Import(ctx, st, parse(t, doc), opt)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	return res
}

func counts(t *testing.T, st *store.Store) (persons, heights, measurements int) {
	t.Helper()
	ps, _ := st.ListPersons(ctx)
	for _, p := range ps {
		hs, _ := st.ListHeights(ctx, p.ID)
		heights += len(hs)
	}
	ms, _ := st.ListMeasurements(ctx, store.MeasurementFilter{})
	return len(ps), heights, len(ms)
}

const full = `{
  "format": "zygos-import", "version": 1,
  "persons": [{"slug": "kuba", "name": "Kuba", "sex": "M", "birth_date": "2015-04-02", "tolerance_kg": 1.5}],
  "heights": [{"person": "kuba", "date": "2024-09-01", "height_cm": 132.5}],
  "measurements": [
    {"person": "kuba", "measured_at": "2024-09-01T07:30:00+02:00", "weight_kg": 28.4, "impedance_ohm": 612, "note": "from OKOK app", "ref": "okok-1"},
    {"measured_at": "2024-09-02T07:31:00Z", "weight_kg": 70.1}
  ]
}`

func TestImportCreatesEverything(t *testing.T) {
	st := openStore(t)
	res := do(t, st, full, Options{})
	if res.PersonsCreated != 1 || res.HeightsCreated != 1 || res.MeasurementsCreated != 2 || res.MeasurementsUnassigned != 1 || res.Errors != 0 || len(res.Items) != 0 {
		t.Fatalf("result: %+v", res)
	}
	kuba, err := st.GetPersonBySlug(ctx, "kuba")
	if err != nil || kuba.ToleranceKg != 1.5 || kuba.BirthDate != "2015-04-02" {
		t.Fatalf("person: %+v %v", kuba, err)
	}
	if hs, _ := st.ListHeights(ctx, kuba.ID); len(hs) != 1 || hs[0].HeightCm != 132.5 {
		t.Errorf("heights: %+v", hs)
	}
	ms, _ := st.ListMeasurements(ctx, store.MeasurementFilter{Asc: true})
	a, b := ms[0], ms[1]
	if a.PersonID == nil || *a.PersonID != kuba.ID || a.Status != store.StatusManual || a.Source != store.SourceImport {
		t.Errorf("assigned import: %+v", a)
	}
	if !a.MeasuredAt.Equal(time.Date(2024, 9, 1, 5, 30, 0, 0, time.UTC)) || a.WeightKg != 28.4 || *a.ImpedanceOhm != 612 || a.Note != "from OKOK app" || a.ImportRef != "okok-1" || a.DeviceID != nil {
		t.Errorf("values: %+v", a)
	}
	if b.PersonID != nil || b.Status != store.StatusUnassigned {
		t.Errorf("a measurement without person must wait in the queue: %+v", b)
	}
}

func TestZonelessTimesUseTheGivenLocation(t *testing.T) {
	prague, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		t.Skip("no tz database")
	}
	st := openStore(t)
	do(t, st, `{"measurements": [
		{"measured_at": "2026-07-01T08:00:00", "weight_kg": 70},
		{"measured_at": "2026-07-01 09:00", "weight_kg": 71},
		{"measured_at": "2026-07-01T08:00:00Z", "weight_kg": 72}]}`, Options{Location: prague})
	ms, _ := st.ListMeasurements(ctx, store.MeasurementFilter{Asc: true})
	want := map[float64]time.Time{
		70: time.Date(2026, 7, 1, 6, 0, 0, 0, time.UTC), // CEST is UTC+2
		71: time.Date(2026, 7, 1, 7, 0, 0, 0, time.UTC),
		72: time.Date(2026, 7, 1, 8, 0, 0, 0, time.UTC), // explicit zone wins
	}
	for _, m := range ms {
		if !m.MeasuredAt.Equal(want[m.WeightKg]) {
			t.Errorf("%v kg: %v, want %v", m.WeightKg, m.MeasuredAt, want[m.WeightKg])
		}
	}
}

func TestImportIsIdempotent(t *testing.T) {
	st := openStore(t)
	do(t, st, full, Options{})
	p0, h0, m0 := counts(t, st)

	res := do(t, st, full, Options{})
	if res.PersonsCreated != 0 || res.PersonsExisting != 1 || res.HeightsCreated != 0 || res.HeightsDuplicate != 1 ||
		res.MeasurementsCreated != 0 || res.MeasurementsDuplicate != 2 || res.Errors != 0 {
		t.Errorf("second import: %+v", res)
	}
	if p, h, m := counts(t, st); p != p0 || h != h0 || m != m0 {
		t.Errorf("counts changed: %d/%d/%d -> %d/%d/%d", p0, h0, m0, p, h, m)
	}
}

func TestDuplicateDetectionWithoutRef(t *testing.T) {
	st := openStore(t)
	jan, _ := st.CreatePerson(ctx, store.Person{Slug: "jan", Name: "Jan", Sex: "M", BirthDate: "1985-03-02"})
	if _, err := st.CreatePerson(ctx, store.Person{Slug: "eva", Name: "Eva", Sex: "F", BirthDate: "1990-01-01"}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 5, 1, 7, 30, 0, 0, time.UTC)
	mk := func(p *store.Person, kg float64) {
		m := store.Measurement{MeasuredAt: at, Source: store.SourceBLE, WeightKg: kg}
		d, _, _ := st.TouchDevice(ctx, "okok", "x", "", at)
		m.DeviceID = &d.ID
		if p != nil {
			m.PersonID, m.Status = &p.ID, store.StatusAuto
		}
		if _, err := st.InsertMeasurement(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	mk(&jan, 80.0) // Jan's reading from the scale

	cases := []struct {
		name string
		doc  string
		dup  bool
	}{
		{"same person, same moment", `{"person":"jan","measured_at":"2026-05-01T07:30:00Z","weight_kg":80.0}`, true},
		{"59 s later, 0.05 kg off", `{"person":"jan","measured_at":"2026-05-01T07:30:59Z","weight_kg":80.05}`, true},
		{"2 minutes later", `{"person":"jan","measured_at":"2026-05-01T07:32:00Z","weight_kg":80.0}`, false},
		{"0.1 kg off", `{"person":"jan","measured_at":"2026-05-01T07:30:00Z","weight_kg":80.1}`, false},
		{"someone else's weighing", `{"person":"eva","measured_at":"2026-05-01T07:30:00Z","weight_kg":80.0}`, false},
		{"no person named: any owner counts", `{"measured_at":"2026-05-01T07:30:00Z","weight_kg":80.0}`, true},
	}
	for _, c := range cases {
		res := do(t, st, `{"measurements":[`+c.doc+`]}`, Options{})
		if got := res.MeasurementsDuplicate == 1; got != c.dup {
			t.Errorf("%s: duplicate = %v, want %v (%+v)", c.name, got, c.dup, res)
		}
	}

	// An unassigned reading of the scale is not "somebody else's": importing it with an owner is a duplicate.
	mk(nil, 65.0)
	res := do(t, st, `{"measurements":[{"person":"eva","measured_at":"2026-05-01T07:30:00Z","weight_kg":65.0}]}`, Options{})
	if res.MeasurementsDuplicate != 1 {
		t.Errorf("unowned reading: %+v", res)
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	st := openStore(t)
	dry := do(t, st, full, Options{DryRun: true})
	if !dry.DryRun || dry.PersonsCreated != 1 || dry.HeightsCreated != 1 || dry.MeasurementsCreated != 2 {
		t.Errorf("dry run result: %+v", dry)
	}
	if p, h, m := counts(t, st); p+h+m != 0 {
		t.Fatalf("dry run wrote %d/%d/%d", p, h, m)
	}
	real := do(t, st, full, Options{})
	real.DryRun = true
	if !reflect.DeepEqual(dry, real) {
		t.Errorf("dry run and real run disagree:\n%+v\n%+v", dry, real)
	}
	if _, _, m := counts(t, st); m != 2 {
		t.Errorf("real run stored %d", m)
	}
}

func TestDryRunSeesDuplicatesWithinThePayload(t *testing.T) {
	st := openStore(t)
	doc := `{"measurements":[
		{"measured_at":"2026-05-01T07:30:00Z","weight_kg":70,"ref":"a"},
		{"measured_at":"2026-05-01T08:30:00Z","weight_kg":71,"ref":"a"},
		{"measured_at":"2026-05-01T09:30:00Z","weight_kg":72},
		{"measured_at":"2026-05-01T09:30:20Z","weight_kg":72}]}`
	res := do(t, st, doc, Options{DryRun: true})
	if res.MeasurementsCreated != 2 || res.MeasurementsDuplicate != 2 {
		t.Errorf("%+v", res)
	}
}

func TestBadItemsAreRejectedGoodOnesImported(t *testing.T) {
	st := openStore(t)
	jan, _ := st.CreatePerson(ctx, store.Person{Slug: "jan", Name: "Jan", Sex: "M", BirthDate: "1985-03-02"})
	if err := st.UpsertHeight(ctx, jan.ID, "2024-01-01", 180); err != nil {
		t.Fatal(err)
	}
	doc := `{
	  "persons": [
	    {"slug": "Bad Slug", "name": "X", "sex": "M", "birth_date": "2000-01-01"},
	    {"slug": "eva", "name": "Eva", "sex": "F", "birth_date": "1990-01-01"},
	    {"slug": "x", "name": "X", "sex": "Q", "birth_date": "2000-01-01"}],
	  "heights": [
	    {"person": "jan", "date": "2024-01-01", "height_cm": 180},
	    {"person": "jan", "date": "2024-01-01", "height_cm": 185},
	    {"person": "jan", "date": "2025-13-01", "height_cm": 180},
	    {"person": "jan", "date": "2025-01-01", "height_cm": 5},
	    {"person": "jan", "date": "2025-01-01"},
	    {"person": "nobody", "date": "2025-01-01", "height_cm": 180},
	    {"person": "jan", "date": "2025-01-01", "height_cm": 181}],
	  "measurements": [
	    {"person": "jan", "measured_at": "2026-05-01T07:30:00Z", "weight_kg": 80},
	    {"person": "jan", "measured_at": "yesterday", "weight_kg": 80},
	    {"person": "jan", "measured_at": "2026-05-02T07:30:00Z"},
	    {"person": "jan", "measured_at": "2026-05-03T07:30:00Z", "weight_kg": 0},
	    {"person": "jan", "measured_at": "2026-05-04T07:30:00Z", "weight_kg": 80, "impedance_ohm": 99999},
	    {"person": "ghost", "measured_at": "2026-05-05T07:30:00Z", "weight_kg": 80},
	    {"person": "eva", "measured_at": "2026-05-06T07:30:00Z", "weight_kg": 60}]
	}`
	res := do(t, st, doc, Options{})
	if res.PersonsCreated != 1 || res.HeightsCreated != 1 || res.HeightsDuplicate != 1 || res.MeasurementsCreated != 2 || res.Errors != 12 { // 2 persons, 5 heights, 5 measurements rejected
		t.Fatalf("result: %+v", res)
	}
	msg := map[string]string{}
	for _, it := range res.Items {
		if it.Status == StatusError {
			msg[it.Kind+"#"+string(rune('0'+it.Index))] = it.Message
		}
	}
	checks := map[string]string{
		"person#0":      "slug",
		"person#2":      "sex",
		"height#1":      "never overwrites",
		"height#2":      "YYYY-MM-DD",
		"height#3":      "out of range",
		"height#4":      "height_cm is required",
		"height#5":      `unknown person "nobody" (known: eva, jan)`,
		"measurement#1": "measured_at",
		"measurement#2": "weight_kg is required",
		"measurement#3": "out of range",
		"measurement#4": "impedance",
		"measurement#5": `unknown person "ghost"`,
	}
	for key, want := range checks {
		if !strings.Contains(msg[key], want) {
			t.Errorf("%s: message %q does not mention %q", key, msg[key], want)
		}
	}
	// Eva was created in the same payload and could be used right away.
	if ms, _ := st.ListMeasurements(ctx, store.MeasurementFilter{}); len(ms) != 2 {
		t.Errorf("stored %d measurements, want 2", len(ms))
	}
	// The existing height was not touched by the conflicting one.
	hs, _ := st.ListHeights(ctx, jan.ID)
	for _, h := range hs {
		if h.MeasuredAt == "2024-01-01" && h.HeightCm != 180 {
			t.Errorf("height overwritten: %+v", h)
		}
	}
}

func TestExistingPersonIsNotChanged(t *testing.T) {
	st := openStore(t)
	jan, _ := st.CreatePerson(ctx, store.Person{Slug: "jan", Name: "Jan", Sex: "M", BirthDate: "1985-03-02", ToleranceKg: 3})
	res := do(t, st, `{"persons":[{"slug":"jan","name":"Honza","sex":"F","birth_date":"2000-01-01"}],
		"measurements":[{"person":"jan","measured_at":"2026-05-01T07:30:00Z","weight_kg":80}]}`, Options{})
	if res.PersonsExisting != 1 || res.PersonsCreated != 0 || res.MeasurementsCreated != 1 {
		t.Errorf("%+v", res)
	}
	got, _ := st.GetPerson(ctx, jan.ID)
	if got.Name != "Jan" || got.Sex != "M" || got.ToleranceKg != 3 {
		t.Errorf("existing person changed: %+v", got)
	}
}

func TestParseJSONRejects(t *testing.T) {
	bad := map[string]string{
		"not json":        `{`,
		"unknown field":   `{"measurements":[{"measured_at":"2026-05-01T07:30:00Z","weight_kg":80,"weigth":1}]}`,
		"unknown root":    `{"measurments":[]}`,
		"wrong format":    `{"format":"other","measurements":[{"measured_at":"x","weight_kg":1}]}`,
		"future version":  `{"version":2,"measurements":[{"measured_at":"x","weight_kg":1}]}`,
		"empty":           `{}`,
		"two documents":   `{"measurements":[{"measured_at":"2026-05-01T07:30:00Z","weight_kg":80}]} {}`,
		"weight as text":  `{"measurements":[{"measured_at":"2026-05-01T07:30:00Z","weight_kg":"80"}]}`,
		"person as array": `{"persons":{}}`,
	}
	for name, doc := range bad {
		if _, err := ParseJSON(strings.NewReader(doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Import(ctx, openStore(t), &Payload{}, Options{}); err == nil {
		t.Error("an empty payload must be refused by Import too")
	}
	big := &Payload{Measurements: make([]MeasurementIn, MaxItems+1)}
	if _, err := Import(ctx, openStore(t), big, Options{}); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("too many items: %v", err)
	}
}

func TestParseCSV(t *testing.T) {
	comma := "measured_at,weight_kg,impedance_ohm,heart_rate_bpm,note,ref\n" +
		"2026-05-01T07:30:00Z,82.4,612,,morning,a1\n" +
		"2026-05-02 07:30,82.1,,64,,\n"
	p, err := ParseCSV(strings.NewReader(comma), "jan")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Measurements) != 2 {
		t.Fatalf("rows: %+v", p.Measurements)
	}
	m := p.Measurements[0]
	if m.Person != "jan" || *m.WeightKg != 82.4 || *m.ImpedanceOhm != 612 || m.HeartRateBPM != nil || m.Note != "morning" || m.Ref != "a1" {
		t.Errorf("row 1: %+v", m)
	}
	if m := p.Measurements[1]; *m.HeartRateBPM != 64 || m.ImpedanceOhm != nil || m.Ref != "" {
		t.Errorf("row 2: %+v", m)
	}

	// Czech spreadsheets: BOM, semicolons, decimal commas, a person column overriding the default.
	semi := "\xef\xbb\xbfperson;measured_at;weight_kg\n;2026-05-01T07:30:00Z;82,4\neva;2026-05-01T07:31:00Z;60,25\n"
	p, err = ParseCSV(strings.NewReader(semi), "jan")
	if err != nil {
		t.Fatal(err)
	}
	if *p.Measurements[0].WeightKg != 82.4 || p.Measurements[0].Person != "jan" || p.Measurements[1].Person != "eva" || *p.Measurements[1].WeightKg != 60.25 {
		t.Errorf("semicolon CSV: %+v", p.Measurements)
	}

	bad := map[string]string{
		"no weight column":  "measured_at,note\n2026-05-01T07:30:00Z,x\n",
		"unknown column":    "measured_at,weight_kg,mood\n2026-05-01T07:30:00Z,80,good\n",
		"duplicate column":  "measured_at,weight_kg,weight_kg\n2026-05-01T07:30:00Z,80,80\n",
		"header only":       "measured_at,weight_kg\n",
		"text weight":       "measured_at,weight_kg\n2026-05-01T07:30:00Z,heavy\n",
		"decimal impedance": "measured_at,weight_kg,impedance_ohm\n2026-05-01T07:30:00Z,80,612.5\n",
		"ragged row":        "measured_at,weight_kg\n2026-05-01T07:30:00Z,80,extra\n",
	}
	for name, doc := range bad {
		if _, err := ParseCSV(strings.NewReader(doc), ""); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The line number is in the message.
	_, err = ParseCSV(strings.NewReader("measured_at,weight_kg\n2026-05-01T07:30:00Z,80\n2026-05-02T07:30:00Z,x\n"), "")
	if err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Errorf("line number missing: %v", err)
	}
	// A CSV import lands in the database like a JSON one; rows without a person wait in the queue.
	st := openStore(t)
	if _, err := Import(ctx, st, mustCSV(t, comma, ""), Options{Location: time.UTC}); err != nil {
		t.Fatal(err)
	}
	if c, _ := st.CountByStatus(ctx); c[store.StatusUnassigned] != 2 {
		t.Errorf("counts: %v", c)
	}
}

func mustCSV(t *testing.T, doc, person string) *Payload {
	t.Helper()
	p, err := ParseCSV(strings.NewReader(doc), person)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The schema describes exactly the fields of the Go types, and requires what the types cannot do without.
func TestSchemaMatchesTypes(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal([]byte(Schema()), &schema); err != nil {
		t.Fatalf("schema is not JSON: %v", err)
	}
	fields := func(v any) (all, required []string) {
		typ := reflect.TypeOf(v)
		for i := 0; i < typ.NumField(); i++ {
			name, opts, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
			all = append(all, name)
			if !strings.Contains(opts, "omitempty") {
				required = append(required, name)
			}
		}
		sort.Strings(all)
		sort.Strings(required)
		return
	}
	keys := func(m map[string]any) []string {
		var out []string
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	strs := func(v any) []string {
		var out []string
		for _, x := range v.([]any) {
			out = append(out, x.(string))
		}
		sort.Strings(out)
		return out
	}
	props := schema["properties"].(map[string]any)
	all, _ := fields(Payload{})
	if got := keys(props); !reflect.DeepEqual(got, all) {
		t.Errorf("root properties %v, types %v", got, all)
	}
	for name, typ := range map[string]any{"persons": PersonIn{}, "heights": HeightIn{}, "measurements": MeasurementIn{}} {
		item := props[name].(map[string]any)["items"].(map[string]any)
		all, required := fields(typ)
		if got := keys(item["properties"].(map[string]any)); !reflect.DeepEqual(got, all) {
			t.Errorf("%s properties %v, types %v", name, got, all)
		}
		if got := strs(item["required"]); !reflect.DeepEqual(got, required) {
			t.Errorf("%s required %v, types %v", name, got, required)
		}
		if item["additionalProperties"] != false {
			t.Errorf("%s must forbid unknown fields like the parser does", name)
		}
	}
	if schema["additionalProperties"] != false {
		t.Error("root must forbid unknown fields")
	}
}

func TestTagsInImportAndCSV(t *testing.T) {
	st := openStore(t)
	payload := `{"format": "zygos-import", "version": 1, "persons": [{"slug": "jan", "name": "Jan", "sex": "M", "birth_date": "1985-03-02"}],
	  "measurements": [
	    {"person": "jan", "measured_at": "2026-05-01T07:30:00Z", "weight_kg": 80, "tags": ["Evening", "illness"]},
	    {"person": "jan", "measured_at": "2026-05-02T07:30:00Z", "weight_kg": 81, "tags": ["tipsy"]}
	  ]}`
	p, err := ParseJSON(strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Import(ctx, st, p, Options{})
	if err != nil || res.MeasurementsCreated != 1 || res.Errors != 1 || !strings.Contains(res.Items[0].Message, `unknown tag "tipsy"`) {
		t.Fatalf("%+v %v", res, err)
	}
	ms, _ := st.ListMeasurements(ctx, store.MeasurementFilter{})
	if len(ms) != 1 || strings.Join(ms[0].Tags, ",") != "evening,illness" {
		t.Errorf("stored tags: %+v", ms)
	}

	csvp, err := ParseCSV(strings.NewReader("measured_at;weight_kg;tags\n2026-05-03T07:30:00Z;82,1;after_workout|clothed\n"), "jan")
	if err != nil || strings.Join(csvp.Measurements[0].Tags, ",") != "after_workout,clothed" {
		t.Errorf("csv tags: %+v %v", csvp, err)
	}
}
