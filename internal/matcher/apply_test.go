package matcher

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/heptau/zygos/internal/store"
)

var ctx = context.Background()

var base = time.Date(2026, 6, 10, 8, 0, 0, 0, time.UTC)

func day(n int) time.Time { return base.AddDate(0, 0, n) }

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "scale.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func mkPerson(t *testing.T, st *store.Store, slug string, tol float64) store.Person {
	t.Helper()
	p, err := st.CreatePerson(ctx, store.Person{Slug: slug, Name: slug, Sex: "M", BirthDate: "1985-03-02", ToleranceKg: tol})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func mkScale(t *testing.T, st *store.Store, addr string, offset, factor float64) store.Device {
	t.Helper()
	d, _, err := st.TouchDevice(ctx, "okok", addr, "", base)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateDeviceCalibration(ctx, d.ID, offset, factor); err != nil {
		t.Fatal(err)
	}
	return d
}

// assigned stores a measurement already assigned to p (history).
func assigned(t *testing.T, st *store.Store, p store.Person, at time.Time, kg float64, dev *store.Device, status string) store.Measurement {
	t.Helper()
	m := store.Measurement{MeasuredAt: at, Source: store.SourceManual, WeightKg: kg, PersonID: &p.ID, Status: status}
	if dev != nil {
		m.Source, m.DeviceID = store.SourceBLE, &dev.ID
	}
	saved, err := st.InsertMeasurement(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// queued stores an unassigned measurement.
func queued(t *testing.T, st *store.Store, at time.Time, kg float64, dev *store.Device) store.Measurement {
	t.Helper()
	m := store.Measurement{MeasuredAt: at, Source: store.SourceManual, WeightKg: kg}
	if dev != nil {
		m.Source, m.DeviceID = store.SourceBLE, &dev.ID
	}
	saved, err := st.InsertMeasurement(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func state(t *testing.T, st *store.Store, id int64) store.Measurement {
	t.Helper()
	m, err := st.GetMeasurement(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAssignComparesCorrectedWeights(t *testing.T) {
	st := openStore(t)
	jan := mkPerson(t, st, "jan", 0.5)
	bed := mkScale(t, st, "bed", 1.0, 1)    // reads 1 kg too low
	bath := mkScale(t, st, "bath", -1.0, 1) // reads 1 kg too high

	assigned(t, st, jan, day(-1), 79.0, &bed, store.StatusManual) // corrected 80.0
	m := queued(t, st, day(0), 81.2, &bath)                       // corrected 80.2

	res, err := Assign(ctx, st, m.ID, Config{})
	if err != nil {
		t.Fatal(err)
	}
	if matchedID(res) != jan.ID || res.Reason != ReasonMatched {
		t.Fatalf("calibrated: %+v", res)
	}
	got := state(t, st, m.ID)
	if got.Status != store.StatusAuto || got.PersonID == nil || *got.PersonID != jan.ID || got.AssignedAt == nil {
		t.Errorf("stored: %+v", got)
	}
	if got.WeightKg != 81.2 {
		t.Errorf("raw weight was changed to %v", got.WeightKg)
	}
	c := res.Candidates[0]
	if c.RefKg != 80.0 || c.DistanceKg > 0.2000001 {
		t.Errorf("candidate worked from raw weights? %+v", c)
	}

	// With both scales uncalibrated the same two raw readings are 2.2 kg apart: no match.
	if err := st.UpdateDeviceCalibration(ctx, bed.ID, 0, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateDeviceCalibration(ctx, bath.ID, 0, 1); err != nil {
		t.Fatal(err)
	}
	m2 := queued(t, st, day(0).Add(time.Hour), 81.2, &bath)
	res, err = Evaluate(ctx, st, m2, Config{})
	if err != nil || res.Reason != ReasonNoCandidate {
		t.Errorf("uncalibrated: %+v %v", res, err)
	}
}

func TestScaleFactorIsApplied(t *testing.T) {
	st := openStore(t)
	jan := mkPerson(t, st, "jan", 0.5)
	scale := mkScale(t, st, "old", 0, 0.98) // reads 2 % too high
	assigned(t, st, jan, day(-1), 80, nil, store.StatusManual)
	m := queued(t, st, day(0), 81.6, &scale) // corrected 79.968
	if res, _ := Assign(ctx, st, m.ID, Config{}); matchedID(res) != jan.ID {
		t.Errorf("factor not applied: %+v", res)
	}
}

func TestAssignLeavesDecisionsAlone(t *testing.T) {
	st := openStore(t)
	jan, eva := mkPerson(t, st, "jan", 2.5), mkPerson(t, st, "eva", 2.5)
	assigned(t, st, jan, day(-1), 80, nil, store.StatusManual)
	assigned(t, st, eva, day(-1), 60, nil, store.StatusManual)

	// A measurement the user assigned to Eva although it looks like Jan's stays hers.
	toEva := assigned(t, st, eva, day(0), 80.2, nil, store.StatusManual)
	res, err := Assign(ctx, st, toEva.ID, Config{})
	if err != nil || res.Reason != ReasonNotPending {
		t.Errorf("manual: %+v %v", res, err)
	}
	if got := state(t, st, toEva.ID); got.PersonID == nil || *got.PersonID != eva.ID || got.Status != store.StatusManual {
		t.Errorf("manual assignment changed: %+v", got)
	}

	// Ignored (a visitor the user dismissed) stays ignored.
	vis := queued(t, st, day(0), 80.1, nil)
	if err := st.SetAssignment(ctx, vis.ID, nil, store.StatusIgnored); err != nil {
		t.Fatal(err)
	}
	if res, _ := Assign(ctx, st, vis.ID, Config{}); res.Reason != ReasonNotPending {
		t.Errorf("ignored: %+v", res)
	}
	n, err := RematchUnassigned(ctx, st, Config{})
	if err != nil || n != 0 {
		t.Errorf("rematch touched %d measurements (%v)", n, err)
	}
	if got := state(t, st, vis.ID); got.Status != store.StatusIgnored {
		t.Errorf("ignored changed: %+v", got)
	}
}

func TestUnmatchedStaysInQueueWithHint(t *testing.T) {
	st := openStore(t)
	jan, eva := mkPerson(t, st, "jan", 2.5), mkPerson(t, st, "eva", 2.5)
	assigned(t, st, jan, day(-1), 80, nil, store.StatusManual)
	assigned(t, st, eva, day(-1), 60, nil, store.StatusManual)

	visitor := queued(t, st, day(0), 95, nil)
	res, err := Assign(ctx, st, visitor.ID, Config{})
	if err != nil || res.PersonID != nil || res.Reason != ReasonNoCandidate {
		t.Fatalf("%+v %v", res, err)
	}
	if got := state(t, st, visitor.ID); got.Status != store.StatusUnassigned || got.PersonID != nil {
		t.Errorf("visitor was assigned: %+v", got)
	}
	if len(res.Candidates) != 2 || res.Candidates[0].PersonID != jan.ID {
		t.Errorf("hint (nearest first): %+v", res.Candidates)
	}
}

func TestEvaluateChangesNothing(t *testing.T) {
	st := openStore(t)
	jan := mkPerson(t, st, "jan", 2.5)
	assigned(t, st, jan, day(-1), 80, nil, store.StatusManual)
	m := queued(t, st, day(0), 80.5, nil)
	rev := func() int64 { p, _ := st.GetPerson(ctx, jan.ID); return p.DataRev }
	before := rev()
	res, err := Evaluate(ctx, st, m, Config{})
	if err != nil || matchedID(res) != jan.ID {
		t.Fatalf("%+v %v", res, err)
	}
	if got := state(t, st, m.ID); got.Status != store.StatusUnassigned || rev() != before {
		t.Errorf("evaluate wrote to the database: %+v", got)
	}
}

func TestRematchUnassignedBuildsOnItself(t *testing.T) {
	st := openStore(t)
	jan := mkPerson(t, st, "jan", 2.5)
	assigned(t, st, jan, day(0), 80, nil, store.StatusManual)

	// Weight creeping up day by day. Each measurement is close to the previous ones, but the last is 4 kg
	// above the only manual one: it fits only because the earlier queue entries were assigned first.
	d1 := queued(t, st, day(1), 81.5, nil)
	d2 := queued(t, st, day(2), 83.0, nil)
	d3 := queued(t, st, day(3), 84.0, nil)
	visitor := queued(t, st, day(2).Add(12*time.Hour), 120, nil)
	before := queued(t, st, day(-2), 80, nil) // taken before Jan's first measurement: nothing to compare with

	n, err := RematchUnassigned(ctx, st, Config{})
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("matched %d, want 3", n)
	}
	for _, m := range []store.Measurement{d1, d2, d3} {
		if got := state(t, st, m.ID); got.Status != store.StatusAuto || *got.PersonID != jan.ID {
			t.Errorf("day %v: %+v", m.MeasuredAt, got)
		}
	}
	for name, m := range map[string]store.Measurement{"visitor": visitor, "before history": before} {
		if got := state(t, st, m.ID); got.Status != store.StatusUnassigned {
			t.Errorf("%s was assigned: %+v", name, got)
		}
	}
	// Run again: the queue is unchanged, nothing new matches.
	if n, err := RematchUnassigned(ctx, st, Config{}); err != nil || n != 0 {
		t.Errorf("second run: %d %v", n, err)
	}
	counts, _ := st.CountByStatus(ctx)
	if counts[store.StatusUnassigned] != 2 || counts[store.StatusAuto] != 3 {
		t.Errorf("counts: %v", counts)
	}
}

func TestRematchRollsBackOnError(t *testing.T) {
	st := openStore(t)
	jan := mkPerson(t, st, "jan", 2.5)
	assigned(t, st, jan, day(0), 80, nil, store.StatusManual)
	m := queued(t, st, day(1), 80.5, nil)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := RematchUnassigned(cancelled, st, Config{}); err == nil {
		t.Error("expected an error from a cancelled context")
	}
	if got := state(t, st, m.ID); got.Status != store.StatusUnassigned {
		t.Errorf("partial result persisted: %+v", got)
	}
}

func TestTwoSimilarPeopleStayInQueue(t *testing.T) {
	st := openStore(t)
	a, b := mkPerson(t, st, "anna", 2.5), mkPerson(t, st, "bob", 2.5)
	assigned(t, st, a, day(-1), 70, nil, store.StatusManual)
	assigned(t, st, b, day(-1), 72, nil, store.StatusManual)
	m := queued(t, st, day(0), 71, nil)
	res, err := Assign(ctx, st, m.ID, Config{})
	if err != nil || res.Reason != ReasonAmbiguousMultiple {
		t.Errorf("%+v %v", res, err)
	}
	if got := state(t, st, m.ID); got.Status != store.StatusUnassigned {
		t.Errorf("assigned despite ambiguity: %+v", got)
	}
}
