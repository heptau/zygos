package api

import (
	"time"

	"github.com/heptau/zygos/internal/analysis"
	"github.com/heptau/zygos/internal/metrics"
	"github.com/heptau/zygos/internal/store"
)

// PointDTO is a point of a time series: unix milliseconds and a value.
type PointDTO struct {
	T int64   `json:"t"`
	V float64 `json:"v"`
}

// SeriesDTO are the chart series of a person. Weight is corrected.
type SeriesDTO struct {
	Weight          []PointDTO `json:"weight"`
	BMI             []PointDTO `json:"bmi"`
	BodyFat         []PointDTO `json:"body_fat"`
	Muscle          []PointDTO `json:"muscle"`
	HeightMeasured  []PointDTO `json:"height_measured"`
	HeightEstimated []PointDTO `json:"height_estimated"`
	HeightReference []PointDTO `json:"height_reference"`
	// What is typical for the age: the weight that goes with the reference BMI
	// at the person's (estimated) height, and that BMI itself. Empty where the
	// WHO table does not reach (under 5 years).
	WeightReference []PointDTO `json:"weight_reference"`
	BMIReference    []PointDTO `json:"bmi_reference"`
	// The usual range around it: percentiles 5 to 95 of the WHO BMI-for-age for
	// children, BMI 18.5 to 25 for adults.
	HeightBandLow  []PointDTO `json:"height_band_low"`
	HeightBandHigh []PointDTO `json:"height_band_high"`
	WeightBandLow  []PointDTO `json:"weight_band_low"`
	WeightBandHigh []PointDTO `json:"weight_band_high"`
	BMIBandLow     []PointDTO `json:"bmi_band_low"`
	BMIBandHigh    []PointDTO `json:"bmi_band_high"`
}

// OverviewDTO is everything the overview of a person shows.
type OverviewDTO struct {
	Person PersonDTO        `json:"person"`
	Rows   []MeasurementDTO `json:"rows"` // newest first, at most maxOverviewRows
	Total  int              `json:"total"`
	Series SeriesDTO        `json:"series"`
}

const maxOverviewRows = 2000 // the table filters and pages these in the GUI; the charts always get everything

func (a *API) deviceMap() (map[int64]store.Device, error) {
	devs, err := a.st.ListDevices(ctx())
	if err != nil {
		return nil, err
	}
	m := make(map[int64]store.Device, len(devs))
	for _, d := range devs {
		m[d.ID] = d
	}
	return m, nil
}

// Overview returns the measurements and chart series of a person.
func (a *API) Overview(personID int64) (OverviewDTO, error) {
	var o OverviewDTO
	p, err := a.st.GetPerson(ctx(), personID)
	if err != nil {
		return o, fail(err)
	}
	hs, err := a.st.ListHeights(ctx(), personID)
	if err != nil {
		return o, fail(err)
	}
	ms, err := a.st.ListMeasurements(ctx(), store.MeasurementFilter{
		PersonID: &personID, Statuses: []string{store.StatusAuto, store.StatusManual}, Asc: true})
	if err != nil {
		return o, fail(err)
	}
	devices, err := a.deviceMap()
	if err != nil {
		return o, fail(err)
	}
	stats, err := a.st.PersonStats(ctx())
	if err != nil {
		return o, fail(err)
	}
	rows := analysis.Build(p, hs, ms, devices, a.loc)

	o.Person = a.personDTO(p, stats[personID], hs)
	o.Total = len(rows)
	o.Rows = make([]MeasurementDTO, 0, min(len(rows), maxOverviewRows))
	for i := len(rows) - 1; i >= 0 && len(o.Rows) < maxOverviewRows; i-- {
		o.Rows = append(o.Rows, measurementDTO(rows[i]))
	}
	o.Series = a.series(p, hs, rows)
	return o, nil
}

func point(t time.Time, v float64) PointDTO { return PointDTO{T: t.UnixMilli(), V: v} }

func (a *API) series(p store.Person, hs []store.HeightLog, rows []analysis.Row) SeriesDTO {
	s := SeriesDTO{Weight: []PointDTO{}, BMI: []PointDTO{}, BodyFat: []PointDTO{}, Muscle: []PointDTO{},
		HeightMeasured: []PointDTO{}, HeightEstimated: []PointDTO{}, HeightReference: []PointDTO{}, WeightReference: []PointDTO{}, BMIReference: []PointDTO{},
		HeightBandLow: []PointDTO{}, HeightBandHigh: []PointDTO{}, WeightBandLow: []PointDTO{}, WeightBandHigh: []PointDTO{}, BMIBandLow: []PointDTO{}, BMIBandHigh: []PointDTO{}}
	for _, r := range rows {
		t := r.M.MeasuredAt
		s.Weight = append(s.Weight, point(t, r.Weight))
		if r.Res.BMI != nil {
			s.BMI = append(s.BMI, point(t, *r.Res.BMI))
		}
		if r.Res.BodyFatPct != nil {
			s.BodyFat = append(s.BodyFat, point(t, *r.Res.BodyFatPct))
		}
		if r.Res.MuscleKg != nil {
			s.Muscle = append(s.Muscle, point(t, *r.Res.MuscleKg))
		}
	}

	pts := analysis.HeightPoints(hs)
	for _, h := range pts {
		s.HeightMeasured = append(s.HeightMeasured, point(h.Date, h.Cm))
	}

	// The time span of the height chart: the person's data, up to today.
	var first, last time.Time
	consider := func(t time.Time) {
		if first.IsZero() || t.Before(first) {
			first = t
		}
		if t.After(last) {
			last = t
		}
	}
	for _, h := range pts {
		consider(h.Date)
	}
	for _, r := range rows {
		consider(analysis.Day(r.M.MeasuredAt, a.loc))
	}
	today := analysis.Day(a.now(), a.loc)
	consider(today)
	if first.IsZero() {
		return s
	}

	// The height chart runs from birth (when known) to today.
	birth := analysis.Birth(p)
	histFirst := first
	if !birth.IsZero() && birth.Before(first) {
		histFirst = birth
	}
	profile := analysis.Profile(p)
	if len(pts) > 0 { // an estimate needs records to be an estimate of this person
		for d := histFirst; !d.After(last); d = d.AddDate(0, 1, 0) {
			if est, ok := metrics.HeightAt(profile, pts, d); ok {
				s.HeightEstimated = append(s.HeightEstimated, point(d, est.Cm))
			}
		}
		if est, ok := metrics.HeightAt(profile, pts, last); ok {
			s.HeightEstimated = append(s.HeightEstimated, point(last, est.Cm))
		}
	}

	// The WHO median for the person's sex: from birth for a child, else over the span of the data.
	start := first.AddDate(0, -3, 0)
	if !birth.IsZero() {
		start = birth
	}
	end := last.AddDate(0, 3, 0)
	for d := start; !d.After(end) && len(s.HeightReference) < 400; d = d.AddDate(0, 3, 0) {
		age := metrics.AgeYears(birth, d)
		if ref := metrics.ReferenceHeight(p.Sex, age); ref > 0 {
			s.HeightReference = append(s.HeightReference, point(d, ref))
			if lo, hi, ok := metrics.ReferenceHeightBand(p.Sex, age); ok {
				s.HeightBandLow = append(s.HeightBandLow, point(d, lo))
				s.HeightBandHigh = append(s.HeightBandHigh, point(d, hi))
			}
		}
	}
	if len(rows) > 0 {
		a.fillBMIReferences(&s, p, pts, first, last)
	}
	return s
}

// fillBMIReferences adds the reference BMI and the weight that goes with it
// (reference BMI x height^2, the height being the estimate for that day) month
// by month over the span of the data.
func (a *API) fillBMIReferences(s *SeriesDTO, p store.Person, pts []metrics.HeightPoint, first, last time.Time) {
	birth := analysis.Birth(p)
	if birth.IsZero() {
		return
	}
	profile := analysis.Profile(p)
	add := func(d time.Time) {
		bmi, ok := metrics.ReferenceBMI(p.Sex, metrics.AgeYears(birth, d))
		if !ok {
			return
		}
		est, ok := metrics.HeightAt(profile, pts, d)
		if !ok {
			return
		}
		hm := est.Cm / 100
		s.BMIReference = append(s.BMIReference, point(d, bmi))
		s.WeightReference = append(s.WeightReference, point(d, bmi*hm*hm))
		if lo, hi, ok := metrics.ReferenceBMIBand(p.Sex, metrics.AgeYears(birth, d)); ok {
			s.BMIBandLow = append(s.BMIBandLow, point(d, lo))
			s.BMIBandHigh = append(s.BMIBandHigh, point(d, hi))
			s.WeightBandLow = append(s.WeightBandLow, point(d, lo*hm*hm))
			s.WeightBandHigh = append(s.WeightBandHigh, point(d, hi*hm*hm))
		}
	}
	for d := first; d.Before(last); d = d.AddDate(0, 1, 0) {
		add(d)
	}
	add(last)
}
