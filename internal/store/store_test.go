package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var ctx = context.Background()

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "dir with space", "scale.db"))
	if err != nil { // also covers creating the missing parent directory and a space in the path
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func newPerson(t *testing.T, s *Store, slug string) Person {
	t.Helper()
	p, err := s.CreatePerson(ctx, Person{Slug: slug, Name: slug, Sex: "M", BirthDate: "1985-03-02"})
	if err != nil {
		t.Fatalf("create person %s: %v", slug, err)
	}
	return p
}

func rev(t *testing.T, s *Store, id int64) int64 {
	t.Helper()
	p, err := s.GetPerson(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return p.DataRev
}

func weight(kg float64, at time.Time) Measurement {
	return Measurement{MeasuredAt: at, Source: SourceManual, WeightKg: kg}
}

func TestOpenIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scale.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	newPerson(t, s, "jan")
	_ = s.Close()

	s2, err := Open(path) // second open must not re-run migrations or lose data
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	ps, err := s2.ListPersons(ctx)
	if err != nil || len(ps) != 1 {
		t.Fatalf("persons = %v, err %v", ps, err)
	}
	var n int
	if err := s2.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil || n != 4 {
		t.Fatalf("schema_migrations rows = %d, err %v", n, err)
	}
}

func TestPersonCRUDAndValidation(t *testing.T) {
	s := openTemp(t)
	p := newPerson(t, s, "jan")
	if p.ToleranceKg != DefaultToleranceKg || p.ID == 0 || p.CreatedAt.IsZero() {
		t.Fatalf("unexpected defaults: %+v", p)
	}
	if _, err := s.CreatePerson(ctx, Person{Slug: "jan", Name: "Jiný", Sex: "M", BirthDate: "2000-01-01"}); !errors.Is(err, ErrDuplicate) {
		t.Errorf("duplicate slug: got %v, want ErrDuplicate", err)
	}
	bad := []Person{
		{Slug: "Jan", Name: "x", Sex: "M", BirthDate: "2000-01-01"},  // uppercase slug
		{Slug: "-jan", Name: "x", Sex: "M", BirthDate: "2000-01-01"}, // leading dash
		{Slug: "j an", Name: "x", Sex: "M", BirthDate: "2000-01-01"}, // space
		{Slug: "a", Name: "", Sex: "M", BirthDate: "2000-01-01"},     // no name
		{Slug: "a", Name: "x", Sex: "X", BirthDate: "2000-01-01"},    // sex
		{Slug: "a", Name: "x", Sex: "M", BirthDate: "01.01.2000"},    // date format
		{Slug: "a", Name: "x", Sex: "M", BirthDate: "2000-01-01", ToleranceKg: -1},
	}
	for _, b := range bad {
		if _, err := s.CreatePerson(ctx, b); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: got %v, want ErrInvalid", b, err)
		}
	}

	p.Name, p.Slug = "Jan Novák", "jan-novak"
	if err := s.UpdatePerson(ctx, p); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetPersonBySlug(ctx, "jan-novak")
	if err != nil || got.Name != "Jan Novák" {
		t.Fatalf("after update: %+v, %v", got, err)
	}
	if _, err := s.GetPersonBySlug(ctx, "jan"); !errors.Is(err, ErrNotFound) {
		t.Errorf("old slug: got %v, want ErrNotFound", err)
	}
	if err := s.UpdatePerson(ctx, Person{ID: 999, Slug: "x", Name: "x", Sex: "M", BirthDate: "2000-01-01", ToleranceKg: 1}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update missing: got %v", err)
	}
}

func TestMeasurementValidationAndRoundTrip(t *testing.T) {
	s := openTemp(t)
	p := newPerson(t, s, "jan")
	at := time.Date(2026, 5, 1, 7, 30, 15, 123_000_000, time.FixedZone("CEST", 2*3600))

	imp, hr := 612, 64
	m := weight(82.45, at)
	m.ImpedanceOhm, m.HeartRateBPM = &imp, &hr
	m.Driver, m.RawPayload, m.Note = "okok", "ab12cd", "morning"
	got, err := s.InsertMeasurement(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	if !got.MeasuredAt.Equal(at) || got.MeasuredAt.Location() != time.UTC {
		t.Errorf("time not normalised to UTC: %v", got.MeasuredAt)
	}
	if got.Status != StatusUnassigned || got.PersonID != nil || got.AssignedAt != nil {
		t.Errorf("default assignment: %+v", got)
	}
	if got.WeightKg != 82.45 || *got.ImpedanceOhm != 612 || *got.HeartRateBPM != 64 || got.ImpedanceHighOhm != nil {
		t.Errorf("values: %+v", got)
	}
	if got.Driver != "okok" || got.RawPayload != "ab12cd" || got.Note != "morning" || got.ImportRef != "" {
		t.Errorf("text fields: %+v", got)
	}

	cases := map[string]Measurement{
		"zero weight":        weight(0, at),
		"huge weight":        weight(900, at),
		"no time":            {Source: SourceBLE, WeightKg: 70},
		"bad source":         {MeasuredAt: at, Source: "x", WeightKg: 70},
		"auto without owner": {MeasuredAt: at, Source: SourceBLE, WeightKg: 70, Status: StatusAuto},
		"owner but ignored":  {MeasuredAt: at, Source: SourceBLE, WeightKg: 70, Status: StatusIgnored, PersonID: &p.ID},
	}
	zero := 0
	cases["zero impedance"] = Measurement{MeasuredAt: at, Source: SourceBLE, WeightKg: 70, ImpedanceOhm: &zero}
	for name, c := range cases {
		if _, err := s.InsertMeasurement(ctx, c); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: got %v, want ErrInvalid", name, err)
		}
	}
}

func TestImportRefIsIdempotencyKey(t *testing.T) {
	s := openTemp(t)
	m := weight(70, time.Now())
	m.Source, m.ImportRef = SourceImport, "okok-2024-09-01-0730"
	if _, err := s.InsertMeasurement(ctx, m); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertMeasurement(ctx, m); !errors.Is(err, ErrDuplicate) {
		t.Errorf("second import: got %v, want ErrDuplicate", err)
	}
	// Measurements without a reference never collide.
	for i := 0; i < 2; i++ {
		if _, err := s.InsertMeasurement(ctx, weight(70, time.Now())); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDataRevTracksEveryChange(t *testing.T) {
	s := openTemp(t)
	a, b := newPerson(t, s, "jan"), newPerson(t, s, "eva")
	base := time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)

	// An unassigned measurement belongs to nobody.
	m, err := s.InsertMeasurement(ctx, weight(80, base))
	if err != nil {
		t.Fatal(err)
	}
	if rev(t, s, a.ID) != 0 || rev(t, s, b.ID) != 0 {
		t.Fatal("unassigned insert must not bump any revision")
	}

	step := func(name string, wantA, wantB bool, do func()) {
		t.Helper()
		ra, rb := rev(t, s, a.ID), rev(t, s, b.ID)
		do()
		if got := rev(t, s, a.ID) > ra; got != wantA {
			t.Errorf("%s: jan bumped = %v, want %v", name, got, wantA)
		}
		if got := rev(t, s, b.ID) > rb; got != wantB {
			t.Errorf("%s: eva bumped = %v, want %v", name, got, wantB)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	step("assign", true, false, func() { must(s.SetAssignment(ctx, m.ID, &a.ID, StatusAuto)) })
	step("correct to other person", true, true, func() { must(s.SetAssignment(ctx, m.ID, &b.ID, StatusManual)) })
	step("unassign", false, true, func() { must(s.SetAssignment(ctx, m.ID, nil, StatusUnassigned)) })
	step("ignore unassigned", false, false, func() { must(s.SetAssignment(ctx, m.ID, nil, StatusIgnored)) })
	step("assign again", true, false, func() { must(s.SetAssignment(ctx, m.ID, &a.ID, StatusManual)) })
	step("delete", true, false, func() { must(s.DeleteMeasurement(ctx, m.ID)) })

	owned := weight(60, base)
	owned.PersonID, owned.Status = &b.ID, StatusAuto
	step("insert assigned", false, true, func() { _, err := s.InsertMeasurement(ctx, owned); must(err) })
	step("height insert", true, false, func() { must(s.UpsertHeight(ctx, a.ID, "2026-01-01", 180)) })
	step("height update", true, false, func() { must(s.UpsertHeight(ctx, a.ID, "2026-01-01", 181)) })
	hs, _ := s.ListHeights(ctx, a.ID)
	step("height delete", true, false, func() { must(s.DeleteHeight(ctx, hs[0].ID)) })
	step("profile change", false, true, func() { b.Name = "Eva Nová"; must(s.UpdatePerson(ctx, b)) })

	revs, err := s.PersonRevisions(ctx)
	if err != nil || len(revs) != 2 || revs[a.ID] != rev(t, s, a.ID) {
		t.Errorf("PersonRevisions = %v, %v", revs, err)
	}
}

func TestDeletePersonReturnsMeasurementsToQueue(t *testing.T) {
	s := openTemp(t)
	p := newPerson(t, s, "jan")
	if err := s.UpsertHeight(ctx, p.ID, "2026-01-01", 180); err != nil {
		t.Fatal(err)
	}
	m := weight(80, time.Now())
	m.PersonID, m.Status = &p.ID, StatusManual
	saved, err := s.InsertMeasurement(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePerson(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetMeasurement(ctx, saved.ID)
	if err != nil || got.Status != StatusUnassigned || got.PersonID != nil || got.AssignedAt != nil {
		t.Fatalf("after delete: %+v, %v", got, err)
	}
	if hs, _ := s.ListHeights(ctx, p.ID); len(hs) != 0 {
		t.Errorf("heights survived: %v", hs)
	}
	if err := s.DeletePerson(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: got %v", err)
	}
}

func TestHeights(t *testing.T) {
	s := openTemp(t)
	p := newPerson(t, s, "kuba")
	for _, h := range []struct {
		date string
		cm   float64
	}{{"2024-09-01", 132.5}, {"2023-09-01", 126}, {"2024-09-01", 133}} {
		if err := s.UpsertHeight(ctx, p.ID, h.date, h.cm); err != nil {
			t.Fatal(err)
		}
	}
	hs, err := s.ListHeights(ctx, p.ID)
	if err != nil || len(hs) != 2 || hs[0].MeasuredAt != "2023-09-01" || hs[1].HeightCm != 133 {
		t.Fatalf("heights = %+v, %v", hs, err)
	}
	for _, bad := range []struct {
		date string
		cm   float64
	}{{"2024-9-1", 100}, {"2024-09-01", 5}, {"2024-09-01", 400}} {
		if err := s.UpsertHeight(ctx, p.ID, bad.date, bad.cm); !errors.Is(err, ErrInvalid) {
			t.Errorf("%v: got %v", bad, err)
		}
	}
	if err := s.UpsertHeight(ctx, 999, "2024-09-01", 100); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown person: got %v, want ErrInvalid (foreign key)", err)
	}
}

func TestListMeasurementsFilters(t *testing.T) {
	s := openTemp(t)
	a, b := newPerson(t, s, "jan"), newPerson(t, s, "eva")
	day := func(d int) time.Time { return time.Date(2026, 5, d, 8, 0, 0, 0, time.UTC) }
	add := func(kg float64, d int, p *Person, st string) {
		m := weight(kg, day(d))
		if p != nil {
			m.PersonID = &p.ID
		}
		m.Status = st
		if _, err := s.InsertMeasurement(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	add(80, 1, &a, StatusAuto)
	add(81, 2, &a, StatusManual)
	add(60, 3, &b, StatusAuto)
	add(70, 4, nil, StatusUnassigned)
	add(71, 5, nil, StatusIgnored)

	list := func(f MeasurementFilter) []float64 {
		ms, err := s.ListMeasurements(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var w []float64
		for _, m := range ms {
			w = append(w, m.WeightKg)
		}
		return w
	}
	eq := func(name string, got, want []float64) {
		t.Helper()
		if len(got) != len(want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
			return
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s: got %v, want %v", name, got, want)
				return
			}
		}
	}
	from, to := day(2), day(4)
	eq("all newest first", list(MeasurementFilter{}), []float64{71, 70, 60, 81, 80})
	eq("person", list(MeasurementFilter{PersonID: &a.ID, Asc: true}), []float64{80, 81})
	eq("queue", list(MeasurementFilter{Statuses: []string{StatusUnassigned}}), []float64{70})
	eq("auto or manual", list(MeasurementFilter{Statuses: []string{StatusAuto, StatusManual}, Asc: true}), []float64{80, 81, 60})
	eq("range [from,to)", list(MeasurementFilter{From: &from, To: &to, Asc: true}), []float64{81, 60})
	eq("limit", list(MeasurementFilter{Limit: 2}), []float64{71, 70})

	counts, err := s.CountByStatus(ctx)
	if err != nil || counts[StatusAuto] != 2 || counts[StatusUnassigned] != 1 || counts[StatusIgnored] != 1 {
		t.Errorf("counts = %v, %v", counts, err)
	}
}

func TestSubSecondOrdering(t *testing.T) {
	s := openTemp(t)
	base := time.Date(2026, 5, 1, 8, 0, 5, 0, time.UTC)
	for _, at := range []time.Time{base.Add(500 * time.Millisecond), base, base.Add(time.Second)} {
		if _, err := s.InsertMeasurement(ctx, weight(70+float64(at.Nanosecond())/1e9, at)); err != nil {
			t.Fatal(err)
		}
	}
	ms, _ := s.ListMeasurements(ctx, MeasurementFilter{Asc: true})
	for i := 1; i < len(ms); i++ {
		if !ms[i-1].MeasuredAt.Before(ms[i].MeasuredAt) {
			t.Fatalf("not ordered: %v then %v", ms[i-1].MeasuredAt, ms[i].MeasuredAt)
		}
	}
}

func TestDevices(t *testing.T) {
	s := openTemp(t)
	t0 := time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)
	d, created, err := s.TouchDevice(ctx, "okok", "AA-BB", "", t0)
	if err != nil || !created || d.Status != DevicePending || d.Name != "AA-BB" {
		t.Fatalf("first touch: %+v created=%v err=%v", d, created, err)
	}
	if err := s.SetDeviceStatus(ctx, d.ID, DeviceApproved); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameDevice(ctx, d.ID, "Koupelna"); err != nil {
		t.Fatal(err)
	}
	d2, created, err := s.TouchDevice(ctx, "okok", "AA-BB", "Chipsea-BLE", t0.Add(time.Minute))
	if err != nil || created {
		t.Fatalf("second touch: created=%v err=%v", created, err)
	}
	if d2.ID != d.ID || d2.Status != DeviceApproved || d2.Name != "Koupelna" || d2.Model != "Chipsea-BLE" || !d2.LastSeenAt.Equal(t0.Add(time.Minute)) || !d2.FirstSeenAt.Equal(t0) {
		t.Errorf("second touch kept wrong state: %+v", d2)
	}
	// An out-of-order older sighting must not move last-seen back.
	d3, _, _ := s.TouchDevice(ctx, "okok", "AA-BB", "", t0)
	if !d3.LastSeenAt.Equal(t0.Add(time.Minute)) || d3.Model != "Chipsea-BLE" {
		t.Errorf("older touch regressed: %+v", d3)
	}
	if err := s.SetDeviceStatus(ctx, d.ID, "bogus"); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad status: got %v", err)
	}
	if _, _, err := s.TouchDevice(ctx, "", "x", "", t0); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty driver: got %v", err)
	}
	// A device with measurements cannot be deleted (RESTRICT); an unused one can.
	m := weight(70, t0)
	m.Source, m.DeviceID = SourceBLE, &d.ID
	saved, err := s.InsertMeasurement(ctx, m)
	if err != nil || saved.DeviceID == nil {
		t.Fatalf("insert with device: %+v %v", saved, err)
	}
	if err := s.DeleteDevice(ctx, d.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("delete used device: got %v, want ErrInvalid", err)
	}
	unused, _, _ := s.TouchDevice(ctx, "okok", "CC-DD", "", t0)
	if err := s.DeleteDevice(ctx, unused.ID); err != nil {
		t.Errorf("delete unused device: %v", err)
	}
	// A BLE reading must name its device; manual/import readings need none.
	if _, err := s.InsertMeasurement(ctx, Measurement{MeasuredAt: t0, Source: SourceBLE, WeightKg: 70}); !errors.Is(err, ErrInvalid) {
		t.Errorf("ble without device: got %v, want ErrInvalid", err)
	}
}

func TestDeviceCalibration(t *testing.T) {
	s := openTemp(t)
	t0 := time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)
	bath, _, _ := s.TouchDevice(ctx, "okok", "bath", "", t0)
	bed, _, _ := s.TouchDevice(ctx, "okok", "bed", "", t0)
	if bath.WeightOffsetKg != 0 || bath.WeightScaleFactor != 1 {
		t.Fatalf("defaults: %+v", bath)
	}
	jan, eva := newPerson(t, s, "jan"), newPerson(t, s, "eva")
	add := func(p Person, d Device) {
		m := weight(80, t0)
		m.Source, m.DeviceID, m.PersonID, m.Status = SourceBLE, &d.ID, &p.ID, StatusAuto
		if _, err := s.InsertMeasurement(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	add(jan, bath)
	add(eva, bed)
	janRev, evaRev := rev(t, s, jan.ID), rev(t, s, eva.ID)

	if err := s.UpdateDeviceCalibration(ctx, bath.ID, -0.5, 1.01); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetDevice(ctx, bath.ID)
	if got.WeightOffsetKg != -0.5 || got.WeightScaleFactor != 1.01 {
		t.Errorf("stored calibration: %+v", got)
	}
	if rev(t, s, jan.ID) <= janRev {
		t.Error("jan is measured on the recalibrated scale: revision must change")
	}
	if rev(t, s, eva.ID) != evaRev {
		t.Error("eva uses another scale: revision must not change")
	}
	// The stored raw weight is untouched.
	ms, _ := s.ListMeasurements(ctx, MeasurementFilter{PersonID: &jan.ID})
	if ms[0].WeightKg != 80 {
		t.Errorf("raw weight changed to %v", ms[0].WeightKg)
	}

	for _, bad := range [][2]float64{{25, 1}, {-21, 1}, {0, 0}, {0, 2}, {0, -1}} {
		if err := s.UpdateDeviceCalibration(ctx, bath.ID, bad[0], bad[1]); !errors.Is(err, ErrInvalid) {
			t.Errorf("%v: got %v, want ErrInvalid", bad, err)
		}
	}
	if err := s.UpdateDeviceCalibration(ctx, 999, 0, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing device: got %v", err)
	}
}

func TestSettings(t *testing.T) {
	s := openTemp(t)
	if _, err := s.Setting(ctx, "export_dir"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if v, _ := s.SettingString(ctx, "export_dir", "def"); v != "def" {
		t.Errorf("default = %q", v)
	}
	bookmark := []byte{0, 1, 2, 255}
	if err := s.SetSetting(ctx, "export_dir_bookmark", bookmark); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Setting(ctx, "export_dir_bookmark"); string(got) != string(bookmark) {
		t.Errorf("binary round trip: %v", got)
	}
	_ = s.SetSettingString(ctx, "language", "cs")
	_ = s.SetSettingString(ctx, "language", "en")
	if v, _ := s.SettingString(ctx, "language", ""); v != "en" {
		t.Errorf("overwrite: %q", v)
	}
	_ = s.DeleteSetting(ctx, "language")
	if _, err := s.Setting(ctx, "language"); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
}

func TestInTxRollsBack(t *testing.T) {
	s := openTemp(t)
	boom := errors.New("boom")
	err := s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.CreatePerson(ctx, Person{Slug: "jan", Name: "Jan", Sex: "M", BirthDate: "1985-03-02"}); err != nil {
			return err
		}
		if err := tx.InTx(ctx, func(*Store) error { return nil }); err == nil {
			t.Error("nested InTx must fail")
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	if ps, _ := s.ListPersons(ctx); len(ps) != 0 {
		t.Errorf("rolled-back person visible: %v", ps)
	}
	// Commit path, including DeletePerson joining the surrounding transaction.
	err = s.InTx(ctx, func(tx *Store) error {
		p, err := tx.CreatePerson(ctx, Person{Slug: "eva", Name: "Eva", Sex: "F", BirthDate: "1990-01-01"})
		if err != nil {
			return err
		}
		return tx.DeletePerson(ctx, p.ID)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Two Store values on one file model two processes (GUI and CLI/MCP).
func TestSecondConnectionSeesChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scale.db")
	gui, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer gui.Close()
	cli, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()

	p := newPerson(t, gui, "jan")
	before, err := gui.PersonRevisions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	v1, err := gui.DataVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := gui.DataVersion(ctx); v != v1 {
		t.Errorf("data_version changed without writes: %d -> %d", v1, v)
	}

	m := weight(80, time.Now())
	m.PersonID, m.Status = &p.ID, StatusManual
	if _, err := cli.InsertMeasurement(ctx, m); err != nil {
		t.Fatal(err)
	}

	v2, err := gui.DataVersion(ctx)
	if err != nil || v2 == v1 {
		t.Errorf("data_version did not change after external write: %d -> %d (%v)", v1, v2, err)
	}
	after, _ := gui.PersonRevisions(ctx)
	if after[p.ID] <= before[p.ID] {
		t.Errorf("revision of jan did not change: %v -> %v", before, after)
	}
}

func TestConcurrentWritersDoNotFail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scale.db")
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p := newPerson(t, a, "jan")

	errs := make(chan error, 2)
	for _, st := range []*Store{a, b} {
		go func(st *Store) {
			for i := 0; i < 50; i++ {
				m := weight(80, time.Now())
				m.PersonID, m.Status = &p.ID, StatusAuto
				if _, err := st.InsertMeasurement(ctx, m); err != nil {
					errs <- err
					return
				}
			}
			errs <- nil
		}(st)
	}
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("writer failed: %v", err)
		}
	}
	if rev(t, a, p.ID) != 100 {
		t.Errorf("data_rev = %d, want 100 (one bump per insert)", rev(t, a, p.ID))
	}
}

func TestPersonStats(t *testing.T) {
	s := openTemp(t)
	jan, eva := newPerson(t, s, "jan"), newPerson(t, s, "eva")
	for i, day := range []int{3, 1, 2} {
		m := weight(80, time.Date(2026, 5, day, 8, 0, 0, 0, time.UTC))
		m.PersonID, m.Status = &jan.ID, StatusManual
		if _, err := s.InsertMeasurement(ctx, m); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err := s.InsertMeasurement(ctx, weight(70, time.Now())); err != nil { // queue: belongs to nobody
		t.Fatal(err)
	}
	if err := s.UpsertHeight(ctx, jan.ID, "2026-01-01", 180); err != nil {
		t.Fatal(err)
	}
	stats, err := s.PersonStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	j := stats[jan.ID]
	if j.Measurements != 3 || j.Heights != 1 || !j.FirstAt.Equal(time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)) || !j.LastAt.Equal(time.Date(2026, 5, 3, 8, 0, 0, 0, time.UTC)) {
		t.Errorf("jan: %+v", j)
	}
	if e := stats[eva.ID]; e.Measurements != 0 || e.Heights != 0 || e.FirstAt != nil || e.LastAt != nil {
		t.Errorf("eva: %+v", e)
	}
}

func TestDeviceStatsAndFilter(t *testing.T) {
	s := openTemp(t)
	t0 := time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)
	a, _, _ := s.TouchDevice(ctx, "okok", "a", "", t0)
	b, _, _ := s.TouchDevice(ctx, "okok", "b", "", t0)
	for i := 0; i < 3; i++ {
		m := weight(70+float64(i), t0.AddDate(0, 0, i))
		m.Source, m.DeviceID = SourceBLE, &a.ID
		if _, err := s.InsertMeasurement(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := s.DeviceStats(ctx)
	if err != nil || stats[a.ID].Measurements != 3 || !stats[a.ID].LastAt.Equal(t0.AddDate(0, 0, 2)) || stats[b.ID].Measurements != 0 || stats[b.ID].LastAt != nil {
		t.Errorf("stats: %+v %v", stats, err)
	}
	ms, _ := s.ListMeasurements(ctx, MeasurementFilter{DeviceID: &a.ID, Limit: 1})
	if len(ms) != 1 || ms[0].WeightKg != 72 {
		t.Errorf("latest of device: %+v", ms)
	}
	if ms, _ := s.ListMeasurements(ctx, MeasurementFilter{DeviceID: &b.ID}); len(ms) != 0 {
		t.Errorf("device b: %+v", ms)
	}
}

func TestBackup(t *testing.T) {
	s := openTemp(t)
	newPerson(t, s, "jan")
	dst := filepath.Join(t.TempDir(), "backup.db")
	if err := s.Backup(ctx, dst); err != nil {
		t.Fatal(err)
	}
	// The copy is a complete database of its own ...
	c, err := Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	if ps, _ := c.ListPersons(ctx); len(ps) != 1 {
		t.Errorf("backup holds %d persons", len(ps))
	}
	_ = c.Close()
	// ... and a second backup to the same path replaces it.
	newPerson(t, s, "eva")
	if err := s.Backup(ctx, dst); err != nil {
		t.Fatal(err)
	}
	c, _ = Open(dst)
	defer c.Close()
	if ps, _ := c.ListPersons(ctx); len(ps) != 2 {
		t.Errorf("second backup holds %d persons", len(ps))
	}
}

func TestBackupIntoAFileThatExistsAlready(t *testing.T) {
	// A save panel leaves an empty file behind (inside the sandbox that file is the only thing we may touch).
	s := openTemp(t)
	newPerson(t, s, "jan")
	dst := filepath.Join(t.TempDir(), "chosen.db")
	if err := os.WriteFile(dst, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(dst)
	if err := s.Backup(ctx, dst); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(dst); after.Size() == 0 || after.Mode() != before.Mode() {
		t.Errorf("the file must be filled in place: %v -> %v", before.Mode(), after.Mode())
	}
	// Garbage in the file is replaced, not appended to.
	if err := os.WriteFile(dst, []byte(strings.Repeat("x", 1<<20)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Backup(ctx, dst); err != nil {
		t.Fatal(err)
	}
	c, err := Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if ps, err := c.ListPersons(ctx); err != nil || len(ps) != 1 {
		t.Errorf("copy over garbage: %v %v", ps, err)
	}
	// Only the chosen file is touched: nothing else appears next to it.
	if entries, _ := os.ReadDir(filepath.Dir(dst)); len(entries) > 3 { // chosen.db and the -wal/-shm made by Open above
		t.Errorf("stray files: %v", entries)
	}
}

func TestBackupTemporaryFileLivesNextToTheDatabaseAndIsRemoved(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s, err := Open(filepath.Join(dir, "scale.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	newPerson(t, s, "jan")
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "not-writable-or-missing")) // the system temp dir must not matter
	out := filepath.Join(t.TempDir(), "copy.db")
	if err := s.Backup(ctx, out); err != nil {
		t.Fatal(err)
	}
	// also from inside a transaction-bound store
	if err := s.InTx(ctx, func(tx *Store) error { return tx.Backup(ctx, out) }); err == nil {
		t.Log("a transaction cannot VACUUM; either outcome is fine as long as nothing is left behind")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".backup-") {
			t.Errorf("temporary file left behind: %s", e.Name())
		}
	}
}

func TestDeviceConfig(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	d, _, err := st.TouchDevice(ctx, "xiaomi", "ADDR", "S400", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Config) != 0 {
		t.Fatalf("new device config %v", d.Config)
	}
	if err := st.SetDeviceConfig(ctx, d.ID, map[string]string{"bindkey": "00112233445566778899aabbccddeeff", "mac": "", "slot": "2"}); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetDevice(ctx, d.ID)
	if len(got.Config) != 2 || got.Config["bindkey"] != "00112233445566778899aabbccddeeff" || got.Config["slot"] != "2" {
		t.Errorf("config %v", got.Config)
	}
	if err := st.SetDeviceConfig(ctx, 999, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing device: %v", err)
	}
	if err := st.SetDeviceConfig(ctx, d.ID, map[string]string{"": "x"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty key: %v", err)
	}
}
