package api

import (
	"encoding/csv"
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/heptau/zygos/internal/analysis"
	"github.com/heptau/zygos/internal/store"
)

// csvNum formats an optional number for the CSV: empty when it cannot be computed.
func csvNum(v *float64, dp int) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', dp, 64)
}

func csvInt(v *int) string {
	if v == nil {
		return ""
	}
	return strconv.Itoa(*v)
}

// ExportMeasurementsCSV asks where to save and writes all assigned measurements of a person there as CSV
// (corrected weight, the raw one, and the metrics computed now). It returns the path, or "" if the dialog
// was dismissed.
func (a *API) ExportMeasurementsCSV(personID int64) (string, error) {
	p, err := a.st.GetPerson(ctx(), personID)
	if err != nil {
		return "", fail(err)
	}
	hs, err := a.st.ListHeights(ctx(), personID)
	if err != nil {
		return "", fail(err)
	}
	ms, err := a.st.ListMeasurements(ctx(), store.MeasurementFilter{
		PersonID: &personID, Statuses: []string{store.StatusAuto, store.StatusManual}, Asc: true})
	if err != nil {
		return "", fail(err)
	}
	devices, err := a.deviceMap()
	if err != nil {
		return "", fail(err)
	}
	rows := analysis.Build(p, hs, ms, devices, a.loc)

	path, err := a.host.SaveFile("", p.Slug+"-measurements.csv")
	if errors.Is(err, ErrCancelled) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"measured_at", "scale", "weight_kg", "raw_weight_kg", "impedance_ohm", "heart_rate_bpm", "height_cm", "height_source",
		"bmi", "body_fat_pct", "muscle_kg", "water_pct", "bmr_kcal", "assignment", "tags", "note"})
	for _, r := range rows {
		d := measurementDTO(r)
		_ = w.Write([]string{r.M.MeasuredAt.In(a.loc).Format("2006-01-02T15:04:05"), d.ScaleName,
			strconv.FormatFloat(d.WeightKg, 'f', 2, 64), strconv.FormatFloat(d.RawKg, 'f', 2, 64), csvInt(d.Impedance), csvInt(d.HeartRate),
			csvNum(d.HeightCm, 1), d.HeightSource, csvNum(d.Metrics.BMI, 1), csvNum(d.Metrics.BodyFatPct, 1), csvNum(d.Metrics.MuscleKg, 1),
			csvNum(d.Metrics.WaterPct, 1), csvNum(d.Metrics.BMRKcal, 0), d.Status, strings.Join(d.Tags, "|"), d.Note})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return "", err
	}
	return path, f.Close()
}
