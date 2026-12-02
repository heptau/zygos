// Package analysis turns a person's stored raw data into rows of corrected
// weights and derived metrics. It is shared by everything that shows or
// exports measurements (the GUI and the Markdown export), so they always
// agree: calibration of the scale, the height of the day (measured or
// estimated) and the metrics computed from them.
package analysis

import (
	"sort"
	"time"

	"github.com/heptau/zygos/internal/metrics"
	"github.com/heptau/zygos/internal/store"
)

// Row is one measurement with its derived values.
type Row struct {
	M      store.Measurement
	Weight float64 // corrected by the calibration of its scale
	Scale  string  // scale name, "manual entry" or "import"
	Height *metrics.HeightEstimate
	Age    float64
	// WHO height-for-age percentile of a measured height (a record within 3
	// days), for under 19 years; nil otherwise.
	HeightPercentile *float64
	Res              metrics.Result
	Local            time.Time // measurement time in the display zone
}

// Birth parses a person's birth date (zero time if it is malformed).
func Birth(p store.Person) time.Time {
	t, _ := time.Parse("2006-01-02", p.BirthDate)
	return t
}

// Profile is what the height estimate needs to know about a person.
func Profile(p store.Person) metrics.HeightProfile {
	return metrics.HeightProfile{Sex: p.Sex, BirthDate: Birth(p)}
}

// HeightPoints converts height records for metrics.HeightAt.
func HeightPoints(heights []store.HeightLog) []metrics.HeightPoint {
	var pts []metrics.HeightPoint
	for _, h := range heights {
		if t, err := time.Parse("2006-01-02", h.MeasuredAt); err == nil {
			pts = append(pts, metrics.HeightPoint{Date: t, Cm: h.HeightCm})
		}
	}
	return pts
}

// importOrigins names the origin stored with imported measurements (importer.Origin*).
var importOrigins = map[string]string{"okok_app": "OKOK app", "csv": "CSV", "json": "JSON", "mcp": "AI agent"}

// ScaleName names where a measurement came from.
func ScaleName(m store.Measurement, devices map[int64]store.Device) string {
	switch {
	case m.DeviceID != nil:
		if dev, ok := devices[*m.DeviceID]; ok {
			return dev.Name
		}
		return "unknown scale"
	case m.Source == store.SourceImport:
		if label, ok := importOrigins[m.Driver]; ok {
			return "import (" + label + ")"
		}
		return "import"
	default:
		return "manual entry"
	}
}

// Calibration returns the calibration of a measurement's scale (none for
// readings without one).
func Calibration(m store.Measurement, devices map[int64]store.Device) metrics.Calibration {
	if m.DeviceID != nil {
		if dev, ok := devices[*m.DeviceID]; ok {
			return metrics.Calibration{OffsetKg: dev.WeightOffsetKg, ScaleFactor: dev.WeightScaleFactor}
		}
	}
	return metrics.Calibration{}
}

// Day is the calendar date of a time in loc, as a date-only time.
func Day(t time.Time, loc *time.Location) time.Time {
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC)
}

// Build computes the rows of a person's measurements, oldest first.
func Build(p store.Person, heights []store.HeightLog, ms []store.Measurement, devices map[int64]store.Device, loc *time.Location) []Row {
	birth := Birth(p)
	profile := Profile(p)
	points := HeightPoints(heights)

	sorted := append([]store.Measurement(nil), ms...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if !sorted[i].MeasuredAt.Equal(sorted[j].MeasuredAt) {
			return sorted[i].MeasuredAt.Before(sorted[j].MeasuredAt)
		}
		return sorted[i].ID < sorted[j].ID
	})
	rows := make([]Row, 0, len(sorted))
	for _, m := range sorted {
		day := Day(m.MeasuredAt, loc)
		r := Row{M: m, Local: m.MeasuredAt.In(loc), Scale: ScaleName(m, devices), Age: metrics.AgeYears(birth, day)}
		r.Weight = Calibration(m, devices).Apply(m.WeightKg)
		in := metrics.Input{Sex: p.Sex, AgeYears: r.Age, WeightKg: r.Weight, ImpedanceOhm: m.ImpedanceOhm}
		if est, ok := metrics.HeightAt(profile, points, day); ok {
			r.Height = &est
			in.HeightCm = &est.Cm
			if est.Source == metrics.HeightMeasured {
				if pc, ok := metrics.HeightPercentile(p.Sex, r.Age, est.Cm); ok {
					r.HeightPercentile = &pc
				}
			}
		}
		r.Res = metrics.Compute(in)
		rows = append(rows, r)
	}
	return rows
}
