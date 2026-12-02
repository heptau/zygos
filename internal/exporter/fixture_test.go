package exporter

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/heptau/zygos/internal/store"
)

var ctx = context.Background()

// A fixed zone keeps the golden files independent of the machine's zone.
var cest = time.FixedZone("CEST", 2*3600)

var clock = time.Date(2026, 5, 2, 10, 0, 0, 0, time.UTC)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "scale.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.SetClock(func() time.Time { return clock })
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func utc(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, time.UTC)
}

// must unwraps a (value, error) pair; a failure panics, which fails the test with a stack trace.
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type fixture struct {
	jan, kuba    store.Person
	bath, bed    store.Device
	ignored, que store.Measurement
}

func scale(t *testing.T, st *store.Store, addr, name string, offset, factor float64) store.Device {
	t.Helper()
	d, _, err := st.TouchDevice(ctx, "okok", addr, "", clock)
	check(t, err)
	check(t, st.RenameDevice(ctx, d.ID, name))
	check(t, st.UpdateDeviceCalibration(ctx, d.ID, offset, factor))
	return must(st.GetDevice(ctx, d.ID))
}

func weigh(t *testing.T, st *store.Store, p *store.Person, dev *store.Device, at time.Time, kg float64, imp, hr *int, status string) store.Measurement {
	t.Helper()
	m := store.Measurement{MeasuredAt: at, ReceivedAt: at.Add(2 * time.Second), Source: store.SourceBLE, WeightKg: kg,
		ImpedanceOhm: imp, HeartRateBPM: hr, Status: status}
	if dev != nil {
		m.DeviceID = &dev.ID
	} else {
		m.Source = store.SourceImport
	}
	if p != nil {
		m.PersonID = &p.ID
	}
	return must(st.InsertMeasurement(ctx, m))
}

func ip(v int) *int { return &v }

// build creates the household used by the golden files: an adult with two
// calibrated scales and a growing child.
func build(t *testing.T, st *store.Store) fixture {
	t.Helper()
	var f fixture
	f.jan = must(st.CreatePerson(ctx, store.Person{Slug: "jan", Name: "Jan Novák", Sex: "M", BirthDate: "1985-03-02"}))
	f.kuba = must(st.CreatePerson(ctx, store.Person{Slug: "kuba", Name: "Kuba", Sex: "M", BirthDate: "2015-04-02", ToleranceKg: 1.5}))
	f.bath = scale(t, st, "bath", "Bathroom", -0.5, 1)
	f.bed = scale(t, st, "bed", "Bedroom", 0.4, 1)

	check(t, st.UpsertHeight(ctx, f.jan.ID, "2024-01-10", 180))
	check(t, st.UpsertHeight(ctx, f.jan.ID, "2026-04-01", 180.4))
	check(t, st.UpsertHeight(ctx, f.kuba.ID, "2025-09-01", 138))
	check(t, st.UpsertHeight(ctx, f.kuba.ID, "2026-03-01", 142))

	weigh(t, st, &f.jan, nil, utc(2025, 12, 15, 8, 0), 83.0, nil, nil, store.StatusManual) // an imported reading
	weigh(t, st, &f.jan, &f.bath, utc(2026, 3, 1, 6, 30), 82.4, ip(520), nil, store.StatusAuto)
	weigh(t, st, &f.jan, &f.bed, utc(2026, 4, 1, 6, 30), 81.0, ip(515), nil, store.StatusManual)
	tagged := weigh(t, st, &f.jan, &f.bath, utc(2026, 4, 20, 6, 30), 81.9, ip(505), nil, store.StatusAuto)
	check(t, st.SetMeasurementContext(ctx, tagged.ID, []string{"evening", "after_workout"}, "after a long run | wet hair"))
	weigh(t, st, &f.jan, &f.bath, utc(2026, 5, 1, 5, 30), 81.2, ip(500), ip(62), store.StatusAuto)

	weigh(t, st, &f.kuba, &f.bed, utc(2026, 3, 1, 7, 0), 33.2, ip(700), nil, store.StatusAuto)
	weigh(t, st, &f.kuba, &f.bed, utc(2026, 4, 5, 7, 0), 33.8, ip(690), nil, store.StatusAuto)
	weigh(t, st, &f.kuba, &f.bed, utc(2026, 5, 1, 7, 0), 34.0, ip(695), nil, store.StatusAuto)

	// Never exported: a visitor in the queue and an ignored reading.
	f.que = weigh(t, st, nil, &f.bath, utc(2026, 5, 1, 12, 0), 95.0, nil, nil, store.StatusUnassigned)
	f.ignored = weigh(t, st, nil, &f.bath, utc(2026, 5, 1, 13, 0), 61.0, nil, nil, store.StatusUnassigned)
	check(t, st.SetAssignment(ctx, f.ignored.ID, nil, store.StatusIgnored))
	return f
}

func (e *Exporter) dataOf(t *testing.T, p store.Person) personData {
	t.Helper()
	return must(e.load(ctx, p))
}

func storePerson(slug string) store.Person {
	return store.Person{Slug: slug, Name: slug, Sex: "F", BirthDate: "1990-01-01"}
}
