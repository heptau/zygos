package api

import (
	"time"

	"github.com/heptau/zygos/internal/analysis"
	"github.com/heptau/zygos/internal/metrics"
	"github.com/heptau/zygos/internal/store"
)

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func tsPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := ts(*t)
	return &s
}

// PersonDTO is a person with a summary.
type PersonDTO struct {
	ID             int64    `json:"id"`
	Slug           string   `json:"slug"`
	Name           string   `json:"name"`
	Sex            string   `json:"sex"`
	BirthDate      string   `json:"birth_date"`
	ToleranceKg    float64  `json:"tolerance_kg"`
	AgeYears       float64  `json:"age_years"`
	Measurements   int      `json:"measurements"`
	LastMeasuredAt *string  `json:"last_measured_at"`
	Heights        int      `json:"heights"`
	HeightCm       *float64 `json:"height_cm"`     // today's height (measured or estimated)
	HeightSource   string   `json:"height_source"` // "measured" or "estimated"

	// The newest height record and its WHO height-for-age percentile (under 19 years only).
	RecordCm         *float64 `json:"height_record_cm"`
	RecordDate       *string  `json:"height_record_date"`
	RecordPercentile *float64 `json:"height_record_percentile"`
	RecordStatus     string   `json:"height_record_status"` // below, within or above the usual range at that age ("" = unknown)
	RecordLowCm      *float64 `json:"height_record_low_cm"`
	RecordHighCm     *float64 `json:"height_record_high_cm"`

	// The usual range of height today, for the sex and age.
	RangeLowCm  *float64 `json:"height_range_low_cm"`
	RangeHighCm *float64 `json:"height_range_high_cm"`
}

// MetricsDTO are the derived values of one measurement; nil = not computable.
type MetricsDTO struct {
	BMI           *float64 `json:"bmi"`
	BMIPercentile *float64 `json:"bmi_percentile"`
	IdealWeightKg *float64 `json:"ideal_weight_kg"`
	BodyFatPct    *float64 `json:"body_fat_pct"`
	BodyFatKg     *float64 `json:"body_fat_kg"`
	LBMKg         *float64 `json:"lbm_kg"`
	MuscleKg      *float64 `json:"muscle_kg"`
	MusclePct     *float64 `json:"muscle_pct"`
	WaterPct      *float64 `json:"water_pct"`
	BoneKg        *float64 `json:"bone_kg"`
	ProteinPct    *float64 `json:"protein_pct"`
	BMRKcal       *float64 `json:"bmr_kcal"`
}

func metricsDTO(r metrics.Result) MetricsDTO {
	return MetricsDTO{BMI: r.BMI, BMIPercentile: r.BMIPercentile, IdealWeightKg: r.IdealWeightKg, BodyFatPct: r.BodyFatPct,
		BodyFatKg: r.BodyFatKg, LBMKg: r.LBMKg, MuscleKg: r.MuscleKg, MusclePct: r.MusclePct, WaterPct: r.WaterPct,
		BoneKg: r.BoneKg, ProteinPct: r.ProteinPct, BMRKcal: r.BMRKcal}
}

// MeasurementDTO is a measurement as the GUI shows it. WeightKg is the
// corrected weight, RawKg what the scale reported.
type MeasurementDTO struct {
	ID           int64    `json:"id"`
	At           string   `json:"at"` // RFC 3339, UTC
	PersonID     *int64   `json:"person_id"`
	ScaleID      *int64   `json:"scale_id"`
	ScaleName    string   `json:"scale_name"`
	Source       string   `json:"source"`
	Status       string   `json:"status"`
	WeightKg     float64  `json:"weight_kg"`
	RawKg        float64  `json:"raw_kg"`
	Impedance    *int     `json:"impedance_ohm"`
	HeartRate    *int     `json:"heart_rate_bpm"`
	Note         string   `json:"note"`
	Tags         []string `json:"tags"`
	HeightCm     *float64 `json:"height_cm"`
	HeightSource string   `json:"height_source"`
	// WHO height-for-age percentile; only for a measured height of someone under 19.
	HeightPercentile *float64   `json:"height_percentile"`
	Metrics          MetricsDTO `json:"metrics"`
}

func measurementDTO(r analysis.Row) MeasurementDTO {
	d := MeasurementDTO{ID: r.M.ID, At: ts(r.M.MeasuredAt), PersonID: r.M.PersonID, ScaleID: r.M.DeviceID, ScaleName: r.Scale,
		Source: r.M.Source, Status: r.M.Status, WeightKg: r.Weight, RawKg: r.M.WeightKg, Impedance: r.M.ImpedanceOhm,
		HeartRate: r.M.HeartRateBPM, Note: r.M.Note, Tags: nonNil(r.M.Tags), Metrics: metricsDTO(r.Res)}
	d.HeightPercentile = r.HeightPercentile
	if r.Height != nil {
		cm := r.Height.Cm
		d.HeightCm, d.HeightSource = &cm, string(r.Height.Source)
	}
	return d
}

// HeightDTO is one height record.
type HeightDTO struct {
	ID   int64   `json:"id"`
	Date string  `json:"date"`
	Cm   float64 `json:"cm"`
}

func heightDTOs(hs []store.HeightLog) []HeightDTO {
	out := make([]HeightDTO, 0, len(hs))
	for i := len(hs) - 1; i >= 0; i-- { // newest first
		out = append(out, HeightDTO{ID: hs[i].ID, Date: hs[i].MeasuredAt, Cm: hs[i].HeightCm})
	}
	return out
}

// ScaleDTO is a scale (device) with its calibration.
type ScaleDTO struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Driver        string  `json:"driver"`
	Address       string  `json:"address"`
	Model         string  `json:"model"`
	Status        string  `json:"status"`
	OffsetKg      float64 `json:"offset_kg"`
	ScaleFactor   float64 `json:"scale_factor"`
	LastSeenAt    string  `json:"last_seen_at"`
	Measurements  int     `json:"measurements"`
	LastReadingAt *string `json:"last_reading_at"`
	// Connects: Zygos connects to this scale (it does not broadcast its measurements).
	Connects bool `json:"connects"`
	// Config lists the values the user enters for this scale (the bindkey and MAC of a Xiaomi S200/S400).
	Config []ScaleConfigDTO `json:"config"`
}

// ScaleConfigDTO is one configuration value of a scale. A secret value is
// never sent back: only whether it is set.
type ScaleConfigDTO struct {
	Key     string `json:"key"`
	Set     bool   `json:"set"`
	Value   string `json:"value"`
	Secret  bool   `json:"secret"`
	Pattern string `json:"pattern"`
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}
