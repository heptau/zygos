// Package metrics derives health metrics from raw measurements at runtime:
// weight calibration, height interpolation and body-composition estimates.
// Nothing here touches the database, so the formulas can change (see
// FormulaVersion) without any migration.
package metrics

import "math"

// FormulaVersion identifies the set of equations below. Bump it whenever any
// result can change; exports are regenerated when it differs from the
// version they were written with.
const FormulaVersion = "2026.1"

// Input is one measurement to evaluate. WeightKg is the corrected weight
// (see Calibration.Apply).
type Input struct {
	Sex          string // "M" or "F"
	AgeYears     float64
	WeightKg     float64
	HeightCm     *float64 // nil if the person has no height record
	ImpedanceOhm *int     // nil if the scale did not send it
}

// Result holds the derived values. A nil field means "cannot be computed
// reliably from the data at hand", never zero.
type Result struct {
	AgeYears float64

	BMI           *float64
	BMIZScore     *float64 // WHO BMI-for-age, children 5-19 years
	BMIPercentile *float64 // WHO BMI-for-age, children 5-19 years
	IdealWeightKg *float64
	BMRKcal       *float64

	// From the impedance (needs height and age >= 12).
	BodyFatPct *float64
	BodyFatKg  *float64
	LBMKg      *float64 // lean (fat-free) body mass
	WaterPct   *float64
	BoneKg     *float64
	ProteinPct *float64

	// Skeletal muscle (needs impedance, height and age >= 18).
	MuscleKg  *float64
	MusclePct *float64
}

// Plausible whole-body impedance of a person standing on a scale.
const (
	minImpedanceOhm = 100
	maxImpedanceOhm = 2000
)

const adultAge = 18.0

// Compute evaluates the input. Without height only the weight-based values
// (BMR of children) are returned; without impedance no body composition.
func Compute(in Input) Result {
	r := Result{AgeYears: in.AgeYears}
	if in.WeightKg <= 0 || in.AgeYears < 0 || (in.Sex != "M" && in.Sex != "F") {
		return r
	}
	w := in.WeightKg
	var h float64
	if in.HeightCm != nil && *in.HeightCm > 0 {
		h = *in.HeightCm
		hm := h / 100
		r.BMI = ptr(w / (hm * hm))
		r.IdealWeightKg = idealWeight(in.Sex, in.AgeYears, hm)
		if in.AgeYears >= whoMinAgeYears && in.AgeYears < whoMaxAgeYears {
			if z, p, ok := bmiForAge(in.Sex, in.AgeYears, *r.BMI); ok {
				r.BMIZScore, r.BMIPercentile = ptr(z), ptr(p)
			}
		}
	}
	r.BMRKcal = bmr(in.Sex, in.AgeYears, w, h)

	if h > 0 && in.ImpedanceOhm != nil && in.AgeYears >= sunMinAge {
		ohm := float64(*in.ImpedanceOhm)
		if ohm >= minImpedanceOhm && ohm <= maxImpedanceOhm {
			bodyComposition(&r, in.Sex, in.AgeYears, w, h, ohm)
		}
	}
	return r
}

func ptr(v float64) *float64 { return &v }

// idealWeight: adults BMI 22; children the median BMI-for-age of the WHO
// reference (when the table covers the age).
func idealWeight(sex string, age, hm float64) *float64 {
	if age >= adultAge {
		return ptr(22 * hm * hm)
	}
	if m, ok := medianBMI(sex, age); ok {
		return ptr(m * hm * hm)
	}
	return nil
}

// bmr is the basal metabolic rate in kcal/day: Mifflin-St Jeor (1990) for
// adults (needs height), Schofield (1985, FAO/WHO/UNU) by weight for under 18.
func bmr(sex string, age, w, h float64) *float64 {
	if age >= adultAge {
		if h <= 0 {
			return nil
		}
		v := 10*w + 6.25*h - 5*age
		if sex == "M" {
			return ptr(v + 5)
		}
		return ptr(v - 161)
	}
	type band struct {
		upTo       float64
		slope, off float64
	}
	var bands []band
	if sex == "M" {
		bands = []band{{3, 59.512, -30.4}, {10, 22.706, 504.3}, {18, 17.686, 658.2}}
	} else {
		bands = []band{{3, 58.317, -31.1}, {10, 20.315, 485.9}, {18, 13.384, 692.6}}
	}
	for _, b := range bands {
		if age < b.upTo {
			return ptr(b.slope*w + b.off)
		}
	}
	return nil
}

// Bioelectrical impedance equations. Height in cm, resistance in Ω, weight in kg.
//
//   - Fat-free mass: Sun et al. 2003 (Am J Clin Nutr 77:331), validated for 12-94 years.
//   - Skeletal muscle mass: Janssen et al. 2000 (J Appl Physiol 89:81), adults.
//
// These are published research equations for hand-to-foot BIA; consumer
// scales measure foot-to-foot and report vendor-specific numbers, so results
// will differ from the vendor app and are estimates only.
const sunMinAge = 12.0

const (
	// Share of the fat-free mass that is water (Wang et al. 1999).
	hydrationOfFFM = 0.732
	// Share of the fat-free mass that is bone mineral: a typical DXA
	// total-body ratio, a crude constant, not an individual measurement.
	boneFractionOfFFM = 0.05

	// Body fat outside this range means the impedance reading is not usable
	// (dry feet, socks, a poor contact): no composition is reported then.
	minPlausibleFatPct = 2.0
	maxPlausibleFatPct = 70.0
)

func ffmSun(sex string, h, w, r float64) float64 {
	x := h * h / r
	if sex == "M" {
		return -10.678 + 0.652*x + 0.262*w + 0.015*r
	}
	return -9.529 + 0.696*x + 0.168*w + 0.016*r
}

func muscleJanssen(sex string, age, h, r float64) float64 {
	s := 0.0
	if sex == "M" {
		s = 1
	}
	return h*h/r*0.401 + s*3.825 - 0.071*age + 5.102
}

func bodyComposition(r *Result, sex string, age, w, h, ohm float64) {
	ffm := ffmSun(sex, h, w, ohm)
	fat := w - ffm
	pct := fat / w * 100
	if ffm <= 0 || math.IsNaN(pct) || pct < minPlausibleFatPct || pct > maxPlausibleFatPct {
		return
	}
	water := hydrationOfFFM * ffm
	bone := boneFractionOfFFM * ffm
	r.BodyFatPct, r.BodyFatKg, r.LBMKg = ptr(pct), ptr(fat), ptr(ffm)
	r.WaterPct = ptr(water / w * 100)
	r.BoneKg = ptr(bone)
	r.ProteinPct = ptr((ffm - water - bone) / w * 100)

	if age >= adultAge {
		if m := muscleJanssen(sex, age, h, ohm); m > 0 && m < ffm {
			r.MuscleKg, r.MusclePct = ptr(m), ptr(m/w*100)
		}
	}
}
