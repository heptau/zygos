package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"github.com/heptau/zygos/internal/backup"
	"github.com/heptau/zygos/internal/i18n"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/heptau/zygos/internal/exporter"
	"github.com/heptau/zygos/internal/store"
)

var cest = time.FixedZone("CEST", 2*3600)

var fixedNow = time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)

type fakeHost struct {
	events   []string
	folder   string
	saveTo   string
	openFrom string
	cancel   bool
}

func (h *fakeHost) Emit(event string, data any) { h.events = append(h.events, event) }
func (h *fakeHost) PickFolder(string) (string, []byte, error) {
	if h.cancel {
		return "", nil, ErrCancelled
	}
	return h.folder, nil, nil
}
func (h *fakeHost) SaveFile(string, string) (string, error) {
	if h.cancel {
		return "", ErrCancelled
	}
	return h.saveTo, nil
}
func (h *fakeHost) OpenFile(string) (string, error) {
	if h.cancel {
		return "", ErrCancelled
	}
	return h.openFrom, nil
}

func (h *fakeHost) take() []string {
	e := h.events
	h.events = nil
	return e
}

func newAPI(t *testing.T) (*API, *fakeHost, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "scale.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := &fakeHost{}
	exp := exporter.New(exporter.Config{Store: st, Open: exporter.FolderOpener(st), Location: cest})
	return New(Config{Store: st, Exporter: exp, Host: h, Location: cest, Version: "test", DataDir: "/data", Now: func() time.Time { return fixedNow }}), h, st
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func ok[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func person(t *testing.T, a *API, name, sex, birth string) PersonDTO {
	t.Helper()
	return ok(a.SavePerson(PersonInput{Slug: Slugify(name), Name: name, Sex: sex, BirthDate: birth}))
}

func ip(v int) *int { return &v }

func TestBootstrapAndLanguage(t *testing.T) {
	a, _, _ := newAPI(t)
	b := ok(a.Bootstrap([]string{"cs-CZ", "en"}))
	if b.Language != "cs" || b.LanguagePref != "auto" || b.Catalog["common.save"] != "Uložit" || b.Version != "test" || len(b.Languages) < 2 {
		t.Fatalf("auto: %+v", b.Language)
	}
	if raw, _ := json.Marshal(b.Languages); !strings.Contains(string(raw), `"code":"cs"`) || !strings.Contains(string(raw), `"name":"Čeština"`) {
		t.Errorf("languages must serialise as code/name: %s", raw)
	}
	b = ok(a.SetLanguage("en", []string{"cs"}))
	if b.Language != "en" || b.Catalog["common.save"] != "Save" || ok(a.Bootstrap(nil)).LanguagePref != "en" {
		t.Errorf("explicit: %+v", b.Language)
	}
	if _, err := a.SetLanguage("ja", nil); code(err) != "invalid" {
		t.Errorf("unknown language: %v", err)
	}
	if b := ok(a.SetLanguage("auto", []string{"cs"})); b.Language != "cs" {
		t.Errorf("back to auto: %v", b.Language)
	}
}

func TestSlugify(t *testing.T) {
	for in, want := range map[string]string{
		"Zbyněk Vanžura": "zbynek-vanzura", "Jan": "jan", "  Eva  Nováková-Svobodová ": "eva-novakova-svobodova",
		"Žluťoučký kůň": "zlutoucky-kun", "Ö Ä Ü": "o-a-u", "--": "person", "": "person", "A_B  C": "a-b-c", "Kuba 2": "kuba-2",
	} {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
	a, _, _ := newAPI(t)
	person(t, a, "Jan", "M", "1985-03-02")
	if s := ok(a.SuggestSlug("Jan")); s != "jan-2" {
		t.Errorf("taken slug: %q", s)
	}
	if s := ok(a.SuggestSlug("Eva")); s != "eva" {
		t.Errorf("free slug: %q", s)
	}
}

func TestPeople(t *testing.T) {
	a, h, _ := newAPI(t)
	jan := person(t, a, "Jan Novák", "M", "1985-03-02")
	if jan.ID == 0 || jan.Slug != "jan-novak" || jan.ToleranceKg != 2.5 || jan.Heights != 0 || jan.HeightCm == nil || jan.HeightSource != "estimated" || jan.AgeYears < 41 || jan.AgeYears > 41.2 {
		t.Fatalf("created: %+v", jan)
	}
	if ev := h.take(); len(ev) != 1 || ev[0] != "data:changed" {
		t.Errorf("events: %v", ev)
	}

	noErr(t, a.SaveHeight(jan.ID, "2025-01-01", 180))
	jan.Name = "Honza"
	upd := ok(a.SavePerson(PersonInput{ID: jan.ID, Slug: jan.Slug, Name: "Honza", Sex: "M", BirthDate: "1985-03-02", ToleranceKg: 3}))
	if upd.Name != "Honza" || upd.ToleranceKg != 3 || upd.Heights != 1 || upd.HeightCm == nil || upd.HeightSource != "estimated" {
		t.Errorf("updated: %+v", upd)
	}
	if _, err := a.SavePerson(PersonInput{Slug: jan.Slug, Name: "X", Sex: "M", BirthDate: "2000-01-01"}); code(err) != "duplicate" {
		t.Errorf("duplicate slug: %v", err)
	}
	if _, err := a.SavePerson(PersonInput{Slug: "x", Name: "X", Sex: "Q", BirthDate: "2000-01-01"}); code(err) != "invalid" {
		t.Errorf("bad sex: %v", err)
	}
	if _, err := a.SavePerson(PersonInput{ID: 999, Slug: "x", Name: "X", Sex: "M", BirthDate: "2000-01-01"}); code(err) != "not_found" {
		t.Errorf("missing person: %v", err)
	}
	if ps := ok(a.People()); len(ps) != 1 || ps[0].Name != "Honza" {
		t.Errorf("People: %+v", ps)
	}
}

func TestHeights(t *testing.T) {
	a, _, _ := newAPI(t)
	kuba := person(t, a, "Kuba", "M", "2015-04-02")
	noErr(t, a.SaveHeight(kuba.ID, "2025-09-01", 138))
	noErr(t, a.SaveHeight(kuba.ID, "2026-03-01", 142))
	hs := ok(a.Heights(kuba.ID))
	if len(hs) != 2 || hs[0].Date != "2026-03-01" || hs[1].Cm != 138 {
		t.Fatalf("newest first: %+v", hs)
	}
	if e := ok(a.HeightOn(kuba.ID, "2026-03-02")); !e.OK || e.Source != "measured" || e.Cm != 142 {
		t.Errorf("near a record: %+v", e)
	}
	if e := ok(a.HeightOn(kuba.ID, "2025-12-01")); e.Source != "estimated" || e.Cm < 138 || e.Cm > 142 {
		t.Errorf("between: %+v", e)
	}
	if _, err := a.HeightOn(kuba.ID, "yesterday"); code(err) != "invalid" {
		t.Errorf("bad date: %v", err)
	}
	if err := a.SaveHeight(kuba.ID, "2026-03-02", 5); code(err) != "invalid" {
		t.Errorf("absurd height: %v", err)
	}
	noErr(t, a.DeleteHeight(hs[0].ID))
	if got := ok(a.Heights(kuba.ID)); len(got) != 1 {
		t.Errorf("after delete: %+v", got)
	}
	if err := a.DeleteHeight(hs[0].ID); code(err) != "not_found" {
		t.Errorf("delete twice: %v", err)
	}
}

func TestAddMeasurementAndMatching(t *testing.T) {
	a, h, _ := newAPI(t)
	jan := person(t, a, "Jan", "M", "1985-03-02")
	eva := person(t, a, "Eva", "F", "1990-01-01")
	bath := ok(a.AddManualScale("Bathroom"))
	noErr(t, ignoreResult(a.SetCalibration(bath.ID, -1.0, 1)))
	h.take()

	// With a person: assigned by hand, even if the weight is odd.
	r := ok(a.AddMeasurement(MeasurementInput{PersonID: &jan.ID, MeasuredAt: "2026-05-01T07:30", WeightKg: 81.0, ScaleID: &bath.ID, ImpedanceOhm: ip(500)}))
	if r.Status != "manual" || r.PersonID == nil || *r.PersonID != jan.ID {
		t.Fatalf("with person: %+v", r)
	}
	ok(a.AddMeasurement(MeasurementInput{PersonID: &eva.ID, MeasuredAt: "2026-05-01T07:40", WeightKg: 60}))
	if ev := h.take(); len(ev) != 2 {
		t.Errorf("events: %v", ev)
	}

	// Without a person the matcher decides, comparing corrected weights (raw 81.6 - 1.0 = 80.6, Jan's is 80.0).
	r = ok(a.AddMeasurement(MeasurementInput{MeasuredAt: "2026-05-02T07:30", WeightKg: 81.6, ScaleID: &bath.ID}))
	if r.Status != "auto" || r.PersonID == nil || *r.PersonID != jan.ID || r.Reason != "matched" {
		t.Errorf("matched: %+v", r)
	}
	// Nobody weighs 120 kg: it waits in the queue.
	r = ok(a.AddMeasurement(MeasurementInput{MeasuredAt: "2026-05-02T08:00", WeightKg: 120}))
	if r.Status != "unassigned" || r.PersonID != nil || r.Reason != "no_candidate" {
		t.Errorf("visitor: %+v", r)
	}

	// The typed time is local (CEST, +2): 07:30 local is 05:30 UTC.
	o := ok(a.Overview(jan.ID))
	var found bool
	for _, m := range o.Rows {
		if m.ID == r.ID {
			continue
		}
		if m.At == "2026-05-01T05:30:00Z" {
			found = true
		}
	}
	if !found {
		t.Errorf("time zone not applied: %+v", o.Rows)
	}
	// An empty time means now.
	now := ok(a.AddMeasurement(MeasurementInput{PersonID: &jan.ID, WeightKg: 80}))
	if o := ok(a.Overview(jan.ID)); o.Rows[0].ID != now.ID || o.Rows[0].At != "2026-05-10T10:00:00Z" {
		t.Errorf("now: %+v", o.Rows[0])
	}

	for name, in := range map[string]MeasurementInput{
		"zero weight": {PersonID: &jan.ID, WeightKg: 0},
		"bad time":    {PersonID: &jan.ID, WeightKg: 80, MeasuredAt: "tomorrow"},
		"bad scale":   {PersonID: &jan.ID, WeightKg: 80, ScaleID: ptr(int64(999))},
		"bad person":  {PersonID: ptr(int64(999)), WeightKg: 80},
	} {
		if _, err := a.AddMeasurement(in); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func ignoreResult(_ ScaleDTO, err error) error { return err }

func TestOverview(t *testing.T) {
	a, _, _ := newAPI(t)
	jan := person(t, a, "Jan", "M", "1985-03-02")
	bed := ok(a.AddManualScale("Bedroom"))
	noErr(t, ignoreResult(a.SetCalibration(bed.ID, 0.4, 1)))
	noErr(t, a.SaveHeight(jan.ID, "2024-01-10", 180))
	for i, kg := range []float64{82.4, 81.0, 81.9} {
		ok(a.AddMeasurement(MeasurementInput{PersonID: &jan.ID, ScaleID: &bed.ID, WeightKg: kg, ImpedanceOhm: ip(520 - 10*i),
			MeasuredAt: time.Date(2026, time.Month(3+i), 1, 7, 0, 0, 0, cest).Format("2006-01-02T15:04")}))
	}
	ok(a.AddMeasurement(MeasurementInput{PersonID: &jan.ID, WeightKg: 83, MeasuredAt: "2025-12-15T10:00"})) // no scale, no impedance

	o := ok(a.Overview(jan.ID))
	if o.Total != 4 || len(o.Rows) != 4 || o.Person.ID != jan.ID {
		t.Fatalf("overview: total %d rows %d", o.Total, len(o.Rows))
	}
	if o.Rows[0].At < o.Rows[1].At { // newest first
		t.Errorf("order: %v %v", o.Rows[0].At, o.Rows[1].At)
	}
	top := o.Rows[0] // 2026-05-01: raw 81.9 on the bedroom scale
	if top.RawKg != 81.9 || top.WeightKg < 82.29 || top.WeightKg > 82.31 || top.ScaleName != "Bedroom" || top.Metrics.BMI == nil || top.Metrics.BodyFatPct == nil || top.HeightCm == nil {
		t.Errorf("top row: %+v", top)
	}
	last := o.Rows[3] // the one without scale and impedance
	if last.WeightKg != 83 || last.ScaleName != "manual entry" || last.Metrics.BodyFatPct != nil || last.Metrics.BMI == nil {
		t.Errorf("bare row: %+v", last)
	}
	s := o.Series
	if len(s.Weight) != 4 || len(s.BMI) != 4 || len(s.BodyFat) != 3 || len(s.Muscle) != 3 || len(s.HeightMeasured) != 1 || len(s.HeightEstimated) < 10 || len(s.HeightReference) < 10 {
		t.Errorf("series: w%d bmi%d fat%d mus%d hm%d he%d hr%d", len(s.Weight), len(s.BMI), len(s.BodyFat), len(s.Muscle), len(s.HeightMeasured), len(s.HeightEstimated), len(s.HeightReference))
	}
	for i := 1; i < len(s.Weight); i++ {
		if s.Weight[i].T <= s.Weight[i-1].T {
			t.Error("series not in time order")
		}
	}
	if s.Weight[len(s.Weight)-1].V != top.WeightKg {
		t.Error("series carries a different weight than the table")
	}

	// A calibration change shows up at once, in the rows and in the series.
	noErr(t, ignoreResult(a.SetCalibration(bed.ID, 1.4, 1)))
	o2 := ok(a.Overview(jan.ID))
	if d := o2.Rows[0].WeightKg - top.WeightKg; d < 0.99 || d > 1.01 {
		t.Errorf("recalibrated weight moved by %v", d)
	}
}

func TestOverviewLimitsRowsButNotSeries(t *testing.T) {
	a, _, st := newAPI(t)
	jan := person(t, a, "Jan", "M", "1985-03-02")
	for i := 0; i < maxOverviewRows+20; i++ {
		_, err := st.InsertMeasurement(ctx(), store.Measurement{MeasuredAt: fixedNow.Add(-time.Duration(i) * time.Hour), Source: store.SourceManual,
			WeightKg: 80, PersonID: &jan.ID, Status: store.StatusManual})
		noErr(t, err)
	}
	o := ok(a.Overview(jan.ID))
	if o.Total != maxOverviewRows+20 || len(o.Rows) != maxOverviewRows || len(o.Series.Weight) != maxOverviewRows+20 {
		t.Errorf("total %d rows %d series %d", o.Total, len(o.Rows), len(o.Series.Weight))
	}
}

func TestQueue(t *testing.T) {
	a, h, _ := newAPI(t)
	jan := person(t, a, "Jan", "M", "1985-03-02")
	eva := person(t, a, "Eva", "F", "1990-01-01")
	ok(a.AddMeasurement(MeasurementInput{PersonID: &jan.ID, WeightKg: 80, MeasuredAt: "2026-05-01T07:00"}))
	ok(a.AddMeasurement(MeasurementInput{PersonID: &eva.ID, WeightKg: 60, MeasuredAt: "2026-05-01T07:10"}))
	ok(a.AddMeasurement(MeasurementInput{WeightKg: 95, MeasuredAt: "2026-05-02T07:00"}))  // visitor
	ok(a.AddMeasurement(MeasurementInput{WeightKg: 70, MeasuredAt: "2026-05-02T07:10"}))  // between the two
	ok(a.AddMeasurement(MeasurementInput{WeightKg: 120, MeasuredAt: "2026-05-02T07:20"})) // visitor

	if n := ok(a.QueueSize()); n != 3 {
		t.Fatalf("queue size %d", n)
	}
	q := ok(a.Unassigned())
	if len(q) != 3 || q[0].Measurement.WeightKg != 120 { // newest first
		t.Fatalf("queue: %+v", q)
	}
	between := q[1]
	if between.Reason != "no_candidate" || len(between.Candidates) != 2 || between.Candidates[0].Name != "Jan" || between.Candidates[0].Within || between.Candidates[0].DiffKg < 9.9 || between.Candidates[0].DiffKg > 10.1 {
		t.Errorf("hint: %+v", between)
	}

	// A new person with a similar weight makes the queue entry matchable; the user triggers "match again".
	h.take()
	tom := person(t, a, "Tom", "M", "1980-01-01")
	ok(a.AddMeasurement(MeasurementInput{PersonID: &tom.ID, WeightKg: 95, MeasuredAt: "2026-05-02T06:00"}))
	n := ok(a.RematchUnassigned())
	if n != 1 || ok(a.QueueSize()) != 2 {
		t.Errorf("rematched %d, queue %d", n, ok(a.QueueSize()))
	}
	if ev := h.take(); len(ev) == 0 {
		t.Error("no event after rematch")
	}
	if n := ok(a.RematchUnassigned()); n != 0 {
		t.Errorf("second rematch %d", n)
	}

	// The user's decisions.
	left := ok(a.Unassigned())
	noErr(t, a.SetAssignment(left[0].Measurement.ID, &eva.ID, "manual"))
	noErr(t, a.SetAssignment(left[1].Measurement.ID, nil, "ignored"))
	if ok(a.QueueSize()) != 0 {
		t.Error("queue not empty")
	}
	if err := a.SetAssignment(left[1].Measurement.ID, &eva.ID, "ignored"); code(err) != "invalid" {
		t.Errorf("inconsistent assignment: %v", err)
	}
	noErr(t, a.DeleteMeasurement(left[0].Measurement.ID))
	if err := a.DeleteMeasurement(left[0].Measurement.ID); code(err) != "not_found" {
		t.Errorf("delete twice: %v", err)
	}
}

func TestDeletePersonReturnsMeasurementsToTheQueue(t *testing.T) {
	a, _, _ := newAPI(t)
	jan := person(t, a, "Jan", "M", "1985-03-02")
	ok(a.AddMeasurement(MeasurementInput{PersonID: &jan.ID, WeightKg: 80, MeasuredAt: "2026-05-01T07:00"}))
	noErr(t, a.DeletePerson(jan.ID))
	if ok(a.QueueSize()) != 1 || len(ok(a.People())) != 0 {
		t.Error("measurement did not go back to the queue")
	}
}

func TestScales(t *testing.T) {
	a, h, _ := newAPI(t)
	if _, err := a.AddManualScale("  "); code(err) != "invalid" {
		t.Errorf("empty name: %v", err)
	}
	s := ok(a.AddManualScale("Bathroom"))
	if s.Name != "Bathroom" || s.Status != "approved" || s.ScaleFactor != 1 || s.OffsetKg != 0 || s.Measurements != 0 || s.Driver != "manual" {
		t.Fatalf("new scale: %+v", s)
	}
	s = ok(a.RenameScale(s.ID, " Koupelna "))
	if s.Name != "Koupelna" {
		t.Errorf("rename: %+v", s)
	}
	s = ok(a.SetScaleStatus(s.ID, "ignored"))
	if s.Status != "ignored" {
		t.Errorf("status: %+v", s)
	}
	if _, err := a.SetScaleStatus(s.ID, "bogus"); code(err) != "invalid" {
		t.Errorf("bad status: %v", err)
	}
	for _, bad := range [][2]float64{{25, 1}, {0, 2}, {0, 0}} {
		if _, err := a.SetCalibration(s.ID, bad[0], bad[1]); code(err) != "invalid" {
			t.Errorf("calibration %v: %v", bad, err)
		}
	}

	// Calibrating from a known weight: the latest reading becomes the true weight.
	if _, err := a.CalibrateFromReference(s.ID, 20); code(err) != "no_reading" {
		t.Errorf("no reading yet: %v", err)
	}
	jan := person(t, a, "Jan", "M", "1985-03-02")
	ok(a.AddMeasurement(MeasurementInput{PersonID: &jan.ID, ScaleID: &s.ID, WeightKg: 20.8, MeasuredAt: "2026-05-01T07:00"}))
	s = ok(a.CalibrateFromReference(s.ID, 20))
	if s.OffsetKg < -0.801 || s.OffsetKg > -0.799 || s.ScaleFactor != 1 || s.Measurements != 1 || s.LastReadingAt == nil {
		t.Errorf("calibrated: %+v", s)
	}
	if o := ok(a.Overview(jan.ID)); o.Rows[0].WeightKg < 19.999 || o.Rows[0].WeightKg > 20.001 || o.Rows[0].RawKg != 20.8 {
		t.Errorf("the corrected weight is the known one: %+v", o.Rows[0])
	}
	// With a factor, the offset accounts for it.
	s = ok(a.SetCalibration(s.ID, 0, 1.02))
	s = ok(a.CalibrateFromReference(s.ID, 20))
	if want := 20 - 20.8*1.02; s.OffsetKg < want-1e-9 || s.OffsetKg > want+1e-9 || s.ScaleFactor != 1.02 {
		t.Errorf("with factor: %+v (want offset %v)", s, want)
	}

	// A scale with measurements cannot be deleted; an unused one can.
	if err := a.DeleteScale(s.ID); code(err) != "scale_in_use" {
		t.Errorf("used scale: %v", err)
	}
	unused := ok(a.AddManualScale("Spare"))
	h.take()
	noErr(t, a.DeleteScale(unused.ID))
	if len(h.take()) == 0 {
		t.Error("no event after delete")
	}
	if all := ok(a.Scales()); len(all) != 1 {
		t.Errorf("scales: %+v", all)
	}
}

func TestImportThroughTheAPI(t *testing.T) {
	a, h, _ := newAPI(t)
	doc := `{"persons":[{"slug":"kuba","name":"Kuba","sex":"M","birth_date":"2015-04-02"}],
	 "measurements":[{"person":"kuba","measured_at":"2024-09-01T07:30:00+02:00","weight_kg":28.4,"ref":"a"},
	                 {"person":"kuba","measured_at":"x","weight_kg":28}]}`
	res := ok(a.PreviewImport(doc, "auto", "", ""))
	if !res.DryRun || res.MeasurementsCreated != 1 || res.Errors != 1 || len(ok(a.People())) != 0 || len(h.take()) != 0 {
		t.Fatalf("preview: %+v", res)
	}
	res = ok(a.RunImport(doc, "json", "", ""))
	if res.PersonsCreated != 1 || res.MeasurementsCreated != 1 {
		t.Fatalf("run: %+v", res)
	}
	if ev := h.take(); len(ev) != 1 || ev[0] != "data:changed" {
		t.Errorf("events: %v", ev)
	}
	if res := ok(a.RunImport(doc, "json", "", "")); res.MeasurementsCreated != 0 || res.MeasurementsDuplicate != 1 || len(h.take()) != 0 {
		t.Errorf("repeat: %+v", res)
	}
	csv := "measured_at;weight_kg\n2024-09-08T07:30:00+02:00;28,6\n"
	if res := ok(a.RunImport(csv, "auto", "kuba", "")); res.MeasurementsCreated != 1 || res.MeasurementsUnassigned != 0 {
		t.Errorf("csv: %+v", res)
	}
	if _, err := a.PreviewImport("{", "auto", "", ""); code(err) != "invalid" {
		t.Errorf("bad json: %v", err)
	}
	if !strings.Contains(a.ImportSchema(), "zygos-import") {
		t.Error("schema")
	}

	// The file dialog.
	file := filepath.Join(t.TempDir(), "data.csv")
	noErr(t, os.WriteFile(file, []byte(csv), 0o600))
	h.openFrom = file
	if f := ok(a.ReadImportFile()); f.Name != "data.csv" || f.Text != csv {
		t.Errorf("file: %+v", f)
	}
	h.cancel = true
	if f := ok(a.ReadImportFile()); f.Name != "" || f.Text != "" {
		t.Errorf("cancelled: %+v", f)
	}
}

func TestSettingsExportAndBackup(t *testing.T) {
	a, h, _ := newAPI(t)
	s := ok(a.Settings())
	if s.ExportSet || s.AmbiguityGapKg != 1.5 || s.Version != "test" {
		t.Errorf("defaults: %+v", s)
	}
	if r := ok(a.ExportNow()); !r.Disabled {
		t.Errorf("export without a folder: %+v", r)
	}

	dir := t.TempDir()
	h.folder = dir
	jan := person(t, a, "Jan", "M", "1985-03-02")
	ok(a.AddMeasurement(MeasurementInput{PersonID: &jan.ID, WeightKg: 80, MeasuredAt: "2026-05-01T07:00"}))
	s = ok(a.ChooseExportFolder())
	if !s.ExportSet || s.ExportFolder != dir {
		t.Fatalf("chosen: %+v", s)
	}
	r := ok(a.ExportNow())
	if r.Disabled || len(r.Written) != 3 || len(r.Errors) != 0 {
		t.Fatalf("export: %+v", r)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "jan.md")); err != nil || !strings.Contains(string(b), "measurement_count: 1") {
		t.Errorf("jan.md: %v %s", err, b)
	}
	h.cancel = true
	if s := ok(a.ChooseExportFolder()); s.ExportFolder != dir {
		t.Error("cancelling must change nothing")
	}
	s = ok(a.ClearExportFolder())
	if s.ExportSet {
		t.Errorf("cleared: %+v", s)
	}

	if s := ok(a.SetMatcherGap(2.5)); s.AmbiguityGapKg != 2.5 {
		t.Errorf("gap: %+v", s)
	}
	for _, bad := range []float64{0, -1, 50} {
		if _, err := a.SetMatcherGap(bad); code(err) != "invalid" {
			t.Errorf("gap %v: %v", bad, err)
		}
	}

	h.cancel = false
	h.saveTo = filepath.Join(t.TempDir(), "backup.db")
	if p := ok(a.BackupDatabase()); p != h.saveTo {
		t.Errorf("backup path %q", p)
	}
	if _, err := os.Stat(h.saveTo); err != nil {
		t.Error(err)
	}
	h.cancel = true
	if p := ok(a.BackupDatabase()); p != "" {
		t.Errorf("cancelled backup: %q", p)
	}
}

func TestScannerStatusWithoutMonitor(t *testing.T) {
	a, _, _ := newAPI(t)
	if s := a.ScannerStatus(); s.State != "starting" || s.Devices == nil {
		t.Errorf("%+v", s)
	}
}

func TestMcpConfig(t *testing.T) {
	a, _, _ := newAPI(t)
	a.cfg.Executable = "/Applications/Zygos.app/Contents/MacOS/Zygos"
	c := ok(a.McpConfig())
	var parsed struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(c.JSON), &parsed); err != nil {
		t.Fatal(err)
	}
	z := parsed.MCPServers["zygos"]
	if z.Command != a.cfg.Executable || len(z.Args) != 1 || z.Args[0] != "mcp" || c.Command != z.Command {
		t.Errorf("config: %s", c.JSON)
	}
	a.cfg.Executable = ""
	if c := ok(a.McpConfig()); c.Command == "" || !strings.Contains(c.JSON, "mcpServers") {
		t.Errorf("default executable: %+v", c)
	}
}

type fakeShell struct {
	on  bool
	err error
}

func (s *fakeShell) LaunchAtLogin() (bool, bool) { return s.on, true }
func (s *fakeShell) SetLaunchAtLogin(on bool) error {
	if s.err != nil {
		return s.err
	}
	s.on = on
	return nil
}

func TestSystemSettings(t *testing.T) {
	a, h, st := newAPI(t)
	s := ok(a.Settings())
	if s.ShellSupported || !s.Notifications {
		t.Fatalf("no shell: %+v", s)
	}
	if _, err := a.SetLaunchAtLogin(true); err == nil || !strings.HasPrefix(err.Error(), "unsupported") {
		t.Errorf("without a shell: %v", err)
	}

	sh := &fakeShell{}
	a.cfg.Shell = sh
	if s = ok(a.Settings()); !s.ShellSupported || !s.LaunchKnown || s.LaunchAtLogin {
		t.Fatalf("with a shell: %+v", s)
	}
	if s = ok(a.SetLaunchAtLogin(true)); !s.LaunchAtLogin || !sh.on {
		t.Errorf("login on: %+v", s)
	}
	sh.err = errors.New("denied")
	if _, err := a.SetLaunchAtLogin(false); err == nil || !strings.HasPrefix(err.Error(), "login_item") || !sh.on {
		t.Errorf("failing login item: %v", err)
	}

	if !s.MenuBar {
		t.Errorf("the menu bar icon is on by default: %+v", s)
	}
	h.take()
	if s = ok(a.SetMenuBarIcon(false)); s.MenuBar {
		t.Errorf("icon off: %+v", s)
	}
	if ev := h.take(); !contains(ev, "menubar:changed") {
		t.Errorf("the shell must be told: %v", ev)
	}
	if s = ok(a.SetMenuBarIcon(true)); !s.MenuBar {
		t.Errorf("icon on: %+v", s)
	}
	if s = ok(a.SetNotifications(false)); s.Notifications {
		t.Errorf("notifications off: %+v", s)
	}
	if v, _ := st.SettingString(ctx(), SettingNotifications, ""); v != "off" {
		t.Errorf("stored %q", v)
	}
	if s = ok(a.SetNotifications(true)); !s.Notifications {
		t.Errorf("notifications on: %+v", s)
	}

	// The language is remembered for the native parts and announced.
	h.take()
	ok(a.Bootstrap([]string{"cs-CZ", "en"}))
	if v, _ := st.SettingString(ctx(), SettingSystemLanguages, ""); v != "cs-CZ,en" {
		t.Errorf("system languages %q", v)
	}
	ok(a.SetLanguage("en", nil))
	if ev := h.take(); !contains(ev, "language:changed") {
		t.Errorf("events %v", ev)
	}
}

func contains(v []string, s string) bool {
	for _, x := range v {
		if x == s {
			return true
		}
	}
	return false
}

func TestBackupFolderSetting(t *testing.T) {
	a, h, st := newAPI(t)
	if s := ok(a.Settings()); s.BackupSupported {
		t.Fatalf("not wired: %+v", s)
	}
	if _, err := a.ChooseBackupFolder(); err == nil || !strings.HasPrefix(err.Error(), "unsupported") {
		t.Errorf("without backups: %v", err)
	}
	b := backup.New(backup.Config{Store: st, Open: backup.Folder(st).Opener(), Now: func() time.Time { return fixedNow }})
	a.cfg.Backups = b
	person(t, a, "Jan", "M", "1985-03-02")
	s := ok(a.Settings())
	if !s.BackupSupported || s.BackupSet || s.BackupCount != 0 || s.BackupLast != nil {
		t.Fatalf("no folder chosen yet: %+v", s)
	}
	if path, err := b.Once(ctx()); path != "" || err != nil {
		t.Fatalf("without a folder nothing is backed up: %q %v", path, err)
	}

	dir := t.TempDir()
	h.folder = dir
	h.cancel = true
	if s = ok(a.ChooseBackupFolder()); s.BackupSet {
		t.Errorf("dismissed dialog: %+v", s)
	}
	h.cancel = false
	s = ok(a.ChooseBackupFolder())
	if !s.BackupSet || s.BackupFolder != dir || s.BackupCount != 1 || s.BackupLast == nil || *s.BackupLast != "zygos-2026-05-10.db" {
		t.Errorf("after choosing (the first copy is made at once): %+v", s)
	}
	if s = ok(a.ClearBackupFolder()); s.BackupSet || s.BackupCount != 0 {
		t.Errorf("cleared: %+v", s)
	}
}

func TestThemeAndShowEmptySettings(t *testing.T) {
	a, _, _ := newAPI(t)
	if s := ok(a.Settings()); s.Theme != "auto" || s.ShowEmpty {
		t.Fatalf("defaults: %+v", s)
	}
	for _, theme := range []string{"dark", "light", "auto"} {
		if s := ok(a.SetTheme(theme)); s.Theme != theme {
			t.Errorf("theme %s: %+v", theme, s)
		}
	}
	if _, err := a.SetTheme("sepia"); err == nil || !strings.HasPrefix(err.Error(), "invalid") {
		t.Errorf("unknown theme: %v", err)
	}
	if s := ok(a.SetShowEmpty(true)); !s.ShowEmpty {
		t.Errorf("show empty: %+v", s)
	}
	b := ok(a.Bootstrap(nil))
	if !b.ShowEmpty || b.Theme != "auto" {
		t.Errorf("the frontend gets both at startup: %+v", b)
	}
	if s := ok(a.SetShowEmpty(false)); s.ShowEmpty {
		t.Errorf("hide empty: %+v", s)
	}
}

func TestMeasurementTags(t *testing.T) {
	a, h, _ := newAPI(t)
	jan := person(t, a, "Jan", "M", "1985-03-02")
	if got := a.MeasurementTags(); len(got) != 7 || got[0] != "after_workout" {
		t.Fatalf("vocabulary: %v", got)
	}
	r := ok(a.AddMeasurement(MeasurementInput{PersonID: &jan.ID, WeightKg: 80, MeasuredAt: "2026-05-01T07:00", Tags: []string{"evening", "illness"}, Note: "flu"}))
	if _, err := a.AddMeasurement(MeasurementInput{PersonID: &jan.ID, WeightKg: 80, Tags: []string{"nope"}}); err == nil || !strings.HasPrefix(err.Error(), "invalid") {
		t.Errorf("unknown tag: %v", err)
	}
	find := func() MeasurementDTO {
		ov := ok(a.Overview(jan.ID))
		for _, row := range ov.Rows {
			if row.ID == r.ID {
				return row
			}
		}
		t.Fatal("measurement not in the overview")
		return MeasurementDTO{}
	}
	if m := find(); strings.Join(m.Tags, ",") != "evening,illness" || m.Note != "flu" {
		t.Errorf("added: %+v", m)
	}
	h.take()
	if err := a.SetMeasurementContext(r.ID, []string{"clothed"}, "shoes on"); err != nil {
		t.Fatal(err)
	}
	if m := find(); strings.Join(m.Tags, ",") != "clothed" || m.Note != "shoes on" {
		t.Errorf("edited: %+v", m)
	}
	if ev := h.take(); !contains(ev, "data:changed") {
		t.Errorf("the GUI must be told: %v", ev)
	}
	if err := a.SetMeasurementContext(r.ID, []string{"x"}, ""); err == nil || !strings.HasPrefix(err.Error(), "invalid") {
		t.Errorf("unknown tag on edit: %v", err)
	}
	if err := a.SetMeasurementContext(9999, nil, ""); err == nil || !strings.HasPrefix(err.Error(), "not_found") {
		t.Errorf("missing: %v", err)
	}
	if m := find(); m.Tags == nil {
		t.Error("tags must serialise as a list")
	}
}

func TestEveryTagIsTranslated(t *testing.T) {
	for _, lang := range []string{"en", "cs"} {
		for _, tag := range store.Tags {
			if got := i18n.T(lang, "tag."+tag); got == "" || got == "tag."+tag {
				t.Errorf("%s: tag %q has no translation", lang, tag)
			}
		}
	}
}

func TestReadImportFileConvertsOKOKSpreadsheet(t *testing.T) {
	a, h, _ := newAPI(t)
	str := func(ref, s string) string { return `<c r="` + ref + `" t="inlineStr"><is><t>` + s + `</t></is></c>` }
	sheet := `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` +
		`<row r="1">` + str("A1", "Testik - Measurement Data") + `</row>` +
		`<row r="2">` + str("A2", "Height：119cm") + `</row>` +
		`<row r="4">` + str("A4", "Date") + str("B4", "Time") + str("C4", "Weight(Kg)") + `</row>` +
		`<row r="5">` + str("A5", "12/01/2026") + str("B5", "06:46") + str("C5", "25.95") + `</row>` +
		`<row r="6">` + str("A6", "06/20/2024") + str("B6", "18:54") + str("C6", "19.65") + `</row></sheetData></worksheet>`
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("xl/worksheets/sheet1.xml")
	_, _ = w.Write([]byte(sheet))
	noErr(t, zw.Close())
	file := filepath.Join(t.TempDir(), "weight.xlsx")
	noErr(t, os.WriteFile(file, buf.Bytes(), 0o600))
	h.openFrom = file

	f := ok(a.ReadImportFile())
	if f.Source != "okok" || f.PersonName != "Testik" || f.Rows != 2 || f.From != "2024-06-20" || f.To != "2026-12-01" || f.HeightCm != 119 {
		t.Fatalf("file: %+v", f)
	}
	if !strings.Contains(f.Text, "2024-06-20T18:54,19.65") {
		t.Errorf("text: %q", f.Text)
	}
	jan := person(t, a, "Testik", "M", "2018-05-01")
	res, err := a.RunImport(f.Text, "auto", jan.Slug, f.Origin)
	if err != nil || res.MeasurementsCreated != 2 || res.Origin != "okok_app" {
		t.Errorf("importing the converted text: %+v %v", res, err)
	}
	if rows := ok(a.Overview(jan.ID)).Rows; len(rows) != 0 && rows[0].ScaleName != "import (OKOK app)" {
		t.Errorf("origin shown as %q", rows[0].ScaleName)
	}

	noErr(t, os.WriteFile(file, []byte("PK\x03\x04 not a spreadsheet"), 0o600))
	if _, err := a.ReadImportFile(); err == nil || !strings.HasPrefix(err.Error(), "invalid") {
		t.Errorf("broken xlsx: %v", err)
	}
}

func TestOverviewHasTypicalWeightAndBMIForTheAge(t *testing.T) {
	a, _, _ := newAPI(t)
	kuba := person(t, a, "Kuba", "M", "2015-04-02") // 11 years at fixedNow
	noErr(t, a.SaveHeight(kuba.ID, "2026-03-01", 142))
	for _, day := range []string{"2026-03-01T07:00", "2026-05-01T07:00"} {
		ok(a.AddMeasurement(MeasurementInput{PersonID: &kuba.ID, WeightKg: 34, MeasuredAt: day}))
	}
	s := ok(a.Overview(kuba.ID)).Series
	if len(s.BMIReference) < 2 || len(s.BMIReference) != len(s.WeightReference) {
		t.Fatalf("reference series: %d %d", len(s.BMIReference), len(s.WeightReference))
	}
	last := len(s.BMIReference) - 1
	bmi := s.BMIReference[last].V
	if bmi < 14 || bmi > 20 {
		t.Errorf("a boy of 11: BMI %.1f", bmi)
	}
	// weight = BMI x height^2 with the height of that day (142 cm measured near the start)
	if w := s.WeightReference[0].V; w < 25 || w > 40 {
		t.Errorf("typical weight %.1f kg", w)
	}
	if len(s.BMIBandLow) != len(s.BMIReference) || len(s.WeightBandHigh) != len(s.WeightReference) {
		t.Fatalf("bands: %d %d", len(s.BMIBandLow), len(s.WeightBandHigh))
	}
	for i := range s.BMIReference {
		if !(s.BMIBandLow[i].V < s.BMIReference[i].V && s.BMIReference[i].V < s.BMIBandHigh[i].V) ||
			!(s.WeightBandLow[i].V < s.WeightReference[i].V && s.WeightReference[i].V < s.WeightBandHigh[i].V) {
			t.Fatalf("point %d is not inside its band", i)
		}
	}
	if s.BMIReference[0].T >= s.BMIReference[last].T {
		t.Error("points must be in time order")
	}

	toddler := person(t, a, "Mimi", "F", "2024-01-01") // under 5: no WHO BMI table
	ok(a.AddMeasurement(MeasurementInput{PersonID: &toddler.ID, WeightKg: 12, MeasuredAt: "2026-05-01T07:00"}))
	if s := ok(a.Overview(toddler.ID)).Series; len(s.WeightReference) != 0 || len(s.BMIReference) != 0 {
		t.Errorf("under 5: %+v", s)
	}
	empty := person(t, a, "Nikdo", "M", "1990-01-01")
	if s := ok(a.Overview(empty.ID)).Series; len(s.WeightReference) != 0 {
		t.Errorf("no measurements, no reference: %+v", s)
	}
	adult := person(t, a, "Jan", "M", "1985-03-02")
	ok(a.AddMeasurement(MeasurementInput{PersonID: &adult.ID, WeightKg: 80, MeasuredAt: "2026-05-01T07:00"}))
	if s := ok(a.Overview(adult.ID)).Series; len(s.BMIReference) == 0 || s.BMIReference[0].V != 22 {
		t.Errorf("adult reference BMI: %+v", s.BMIReference)
	}
}

func TestHeightPercentileInTheOverview(t *testing.T) {
	a, _, _ := newAPI(t)
	kuba := person(t, a, "Kuba", "M", "2015-04-02")
	noErr(t, a.SaveHeight(kuba.ID, "2026-03-01", 142))
	ok(a.AddMeasurement(MeasurementInput{PersonID: &kuba.ID, WeightKg: 34, MeasuredAt: "2026-03-02T07:00"})) // within 3 days: measured
	ok(a.AddMeasurement(MeasurementInput{PersonID: &kuba.ID, WeightKg: 35, MeasuredAt: "2026-05-01T07:00"})) // estimated
	ov := ok(a.Overview(kuba.ID))
	var measured, estimated *MeasurementDTO
	for i := range ov.Rows {
		switch ov.Rows[i].HeightSource {
		case "measured":
			measured = &ov.Rows[i]
		case "estimated":
			estimated = &ov.Rows[i]
		}
	}
	if measured == nil || estimated == nil {
		t.Fatalf("rows: %+v", ov.Rows)
	}
	if measured.HeightPercentile == nil || *measured.HeightPercentile < 20 || *measured.HeightPercentile > 99 {
		t.Errorf("measured height percentile: %v", measured.HeightPercentile)
	}
	if estimated.HeightPercentile != nil {
		t.Errorf("an estimated height has no percentile: %v", *estimated.HeightPercentile)
	}
	if ov.Person.RecordPercentile == nil || ov.Person.RecordDate == nil || *ov.Person.RecordDate != "2026-03-01" || *ov.Person.RecordCm != 142 {
		t.Errorf("newest record: %+v", ov.Person)
	}
	if len(ov.Series.HeightBandLow) == 0 || len(ov.Series.HeightBandLow) != len(ov.Series.HeightBandHigh) {
		t.Errorf("height band: %d %d", len(ov.Series.HeightBandLow), len(ov.Series.HeightBandHigh))
	}

	adult := person(t, a, "Jan", "M", "1985-03-02")
	noErr(t, a.SaveHeight(adult.ID, "2026-03-01", 180))
	ok(a.AddMeasurement(MeasurementInput{PersonID: &adult.ID, WeightKg: 80, MeasuredAt: "2026-03-01T07:00"}))
	ova := ok(a.Overview(adult.ID))
	if ova.Rows[0].HeightPercentile != nil || ova.Person.RecordPercentile != nil {
		t.Errorf("adults have no height percentile: %+v", ova.Person)
	}
	if ova.Person.RecordStatus != "within" || ova.Person.RangeLowCm == nil || *ova.Person.RangeLowCm > 180 || *ova.Person.RangeHighCm < 180 {
		t.Errorf("an adult of 180 cm is within the usual range: %+v", ova.Person)
	}
	if ov.Person.RecordStatus == "" || ov.Person.RecordLowCm == nil || *ov.Person.RecordLowCm >= 142 || *ov.Person.RecordHighCm <= 142 || *ov.Person.RangeHighCm <= *ov.Person.RangeLowCm {
		t.Errorf("a child: %+v", ov.Person)
	}
	short := person(t, a, "Mala", "F", "2016-01-01")
	noErr(t, a.SaveHeight(short.ID, "2026-03-01", 100)) // far below the usual range at 10 years
	if p := ok(a.person(short.ID)); p.RecordStatus != "below" {
		t.Errorf("a very short child: %+v", p)
	}
}

func TestExportMeasurementsCSV(t *testing.T) {
	a, h, _ := newAPI(t)
	jan := person(t, a, "Jan", "M", "1985-03-02")
	noErr(t, a.SaveHeight(jan.ID, "2024-01-10", 180))
	ok(a.AddMeasurement(MeasurementInput{PersonID: &jan.ID, WeightKg: 83.5, MeasuredAt: "2025-12-15T10:00", Tags: []string{"evening"}, Note: "a, b"}))
	h.saveTo = filepath.Join(t.TempDir(), "out.csv")
	if p := ok(a.ExportMeasurementsCSV(jan.ID)); p != h.saveTo {
		t.Fatalf("path %q", p)
	}
	raw, err := os.ReadFile(h.saveTo)
	noErr(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "measured_at,scale,weight_kg") ||
		!strings.HasPrefix(lines[1], "2025-12-15T10:00:00,manual entry,83.50,83.50,") || !strings.HasSuffix(lines[1], `manual,evening,"a, b"`) {
		t.Errorf("csv:\n%s", raw)
	}
	h.cancel = true
	if p := ok(a.ExportMeasurementsCSV(jan.ID)); p != "" {
		t.Errorf("cancelled export wrote %q", p)
	}
}
