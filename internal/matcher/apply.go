package matcher

import (
	"context"
	"fmt"
	"strconv"

	"github.com/heptau/zygos/internal/metrics"
	"github.com/heptau/zygos/internal/store"
)

// ReasonNotPending is reported by Assign for a measurement that is not
// waiting in the queue: the user's decisions (manual, ignored) and earlier
// automatic assignments are never overwritten.
const ReasonNotPending Reason = "not_pending"

// historyLimit is how many of a person's latest measurements are loaded: more
// than the reference needs, so a person with many recent measurements is
// still judged by the newest ones.
const historyLimit = 10

// calibrator turns stored (raw) weights into corrected ones.
type calibrator struct {
	st    *store.Store
	cache map[int64]metrics.Calibration
}

func newCalibrator(st *store.Store) *calibrator {
	return &calibrator{st: st, cache: map[int64]metrics.Calibration{}}
}

// corrected returns the weight of m after the calibration of its scale;
// readings without a scale (manual, import) are not corrected.
func (c *calibrator) corrected(ctx context.Context, m store.Measurement) (float64, error) {
	if m.DeviceID == nil {
		return m.WeightKg, nil
	}
	cal, ok := c.cache[*m.DeviceID]
	if !ok {
		d, err := c.st.GetDevice(ctx, *m.DeviceID)
		if err != nil {
			return 0, fmt.Errorf("matcher: scale %d: %w", *m.DeviceID, err)
		}
		cal = metrics.Calibration{OffsetKg: d.WeightOffsetKg, ScaleFactor: d.WeightScaleFactor}
		c.cache[*m.DeviceID] = cal
	}
	return cal.Apply(m.WeightKg), nil
}

// Evaluate runs the matcher for a stored measurement without changing anything.
func Evaluate(ctx context.Context, st *store.Store, m store.Measurement, cfg Config) (Result, error) {
	return evaluate(ctx, st, newCalibrator(st), m, cfg)
}

func evaluate(ctx context.Context, st *store.Store, cal *calibrator, m store.Measurement, cfg Config) (Result, error) {
	w, err := cal.corrected(ctx, m)
	if err != nil {
		return Result{}, err
	}
	persons, err := st.ListPersons(ctx)
	if err != nil {
		return Result{}, err
	}
	people := make([]Person, 0, len(persons))
	for _, p := range persons {
		ms, err := st.ListMeasurements(ctx, store.MeasurementFilter{
			PersonID: &p.ID,
			Statuses: []string{store.StatusAuto, store.StatusManual},
			To:       &m.MeasuredAt,
			Limit:    historyLimit,
		})
		if err != nil {
			return Result{}, err
		}
		hist := make([]Sample, 0, len(ms))
		for _, h := range ms {
			hw, err := cal.corrected(ctx, h)
			if err != nil {
				return Result{}, err
			}
			hist = append(hist, Sample{At: h.MeasuredAt, WeightKg: hw})
		}
		people = append(people, Person{ID: p.ID, ToleranceKg: p.ToleranceKg, History: hist})
	}
	return Match(w, m.MeasuredAt, people, cfg), nil
}

// Assign matches the measurement with the given id and, if the matcher is
// sure, assigns it (status auto). Only unassigned measurements are touched.
func Assign(ctx context.Context, st *store.Store, id int64, cfg Config) (Result, error) {
	return assign(ctx, st, newCalibrator(st), id, cfg)
}

func assign(ctx context.Context, st *store.Store, cal *calibrator, id int64, cfg Config) (Result, error) {
	m, err := st.GetMeasurement(ctx, id)
	if err != nil {
		return Result{}, err
	}
	if m.Status != store.StatusUnassigned {
		return Result{Reason: ReasonNotPending}, nil
	}
	res, err := evaluate(ctx, st, cal, m, cfg)
	if err != nil || res.PersonID == nil {
		return res, err
	}
	return res, st.SetAssignment(ctx, id, res.PersonID, store.StatusAuto)
}

// RematchUnassigned runs the matcher over the whole queue, oldest first, in
// one transaction, so a measurement assigned early becomes history for the
// later ones. It returns how many measurements were assigned. Manual and
// ignored measurements are never touched.
func RematchUnassigned(ctx context.Context, st *store.Store, cfg Config) (int, error) {
	matched := 0
	err := st.InTx(ctx, func(tx *store.Store) error {
		queue, err := tx.ListMeasurements(ctx, store.MeasurementFilter{Statuses: []string{store.StatusUnassigned}, Asc: true})
		if err != nil {
			return err
		}
		cal := newCalibrator(tx)
		for _, m := range queue {
			res, err := assign(ctx, tx, cal, m.ID, cfg)
			if err != nil {
				return err
			}
			if res.PersonID != nil {
				matched++
			}
		}
		return nil
	})
	return matched, err
}

// SettingGapKg is the settings key of the minimum distance to the next person (kg).
const SettingGapKg = "matcher_gap_kg"

// ConfigFromStore reads the matcher tuning from the settings (defaults for what is not set).
func ConfigFromStore(ctx context.Context, st *store.Store) Config {
	cfg := Config{}
	if s, err := st.SettingString(ctx, SettingGapKg, ""); err == nil && s != "" {
		if v, err := strconv.ParseFloat(s, 64); err == nil && v > 0 {
			cfg.AmbiguityGapKg = v
		}
	}
	return cfg
}
