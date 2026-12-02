package metrics

import (
	"fmt"
	"math"
	"testing"
	"time"
)

func d(y int, m time.Month, day int) time.Time { return time.Date(y, m, day, 0, 0, 0, 0, time.UTC) }

func near(t *testing.T, name string, got *float64, want, tol float64) {
	t.Helper()
	if got == nil {
		t.Errorf("%s = nil, want %.4f", name, want)
		return
	}
	if math.Abs(*got-want) > tol {
		t.Errorf("%s = %.4f, want %.4f (±%g)", name, *got, want, tol)
	}
}

func isNil(t *testing.T, name string, got *float64) {
	t.Helper()
	if got != nil {
		t.Errorf("%s = %.4f, want nil", name, *got)
	}
}

func TestCalibration(t *testing.T) {
	cases := []struct {
		name string
		c    Calibration
		raw  float64
		want float64
	}{
		{"positive offset", Calibration{OffsetKg: 0.5, ScaleFactor: 1}, 80, 80.5},
		{"negative offset", Calibration{OffsetKg: -0.5, ScaleFactor: 1}, 81.9, 81.4},
		{"scale factor", Calibration{ScaleFactor: 1.02}, 100, 102},
		{"factor and offset", Calibration{OffsetKg: -0.5, ScaleFactor: 0.99}, 80, 78.7},
		{"zero value is identity", Calibration{}, 80, 80},
	}
	for _, c := range cases {
		if got := c.c.Apply(c.raw); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: Apply(%v) = %v, want %v", c.name, c.raw, got, c.want)
		}
	}
	if !(Calibration{}).IsIdentity() || !(Calibration{ScaleFactor: 1}).IsIdentity() || (Calibration{OffsetKg: 0.1, ScaleFactor: 1}).IsIdentity() {
		t.Error("IsIdentity wrong")
	}
	// Two scales measuring the same person differ raw, agree once corrected.
	bath, bed := Calibration{OffsetKg: -0.5, ScaleFactor: 1}, Calibration{OffsetKg: 0.4, ScaleFactor: 1}
	if a, b := bath.Apply(81.9), bed.Apply(81.0); math.Abs(a-b) > 1e-9 {
		t.Errorf("scales disagree after calibration: %v vs %v", a, b)
	}
}

func TestAgeYears(t *testing.T) {
	cases := []struct {
		birth, at time.Time
		want      float64
	}{
		{d(2015, 4, 2), d(2026, 4, 2), 11},
		{d(2015, 4, 2), d(2026, 4, 1), 10 + 364.0/365},
		{d(2015, 4, 2), d(2026, 10, 2), 11 + 183.0/365},
		{d(2000, 2, 29), d(2024, 2, 29), 24},
		{d(2000, 2, 29), d(2026, 3, 1), 26}, // a leap-day birthday counts from 1 March
		{d(2015, 4, 2), d(2015, 4, 2), 0},
		{d(2015, 4, 2), d(2014, 4, 2), -1},
	}
	for _, c := range cases {
		if got := AgeYears(c.birth, c.at); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("AgeYears(%v, %v) = %v, want %v", c.birth.Format("2006-01-02"), c.at.Format("2006-01-02"), got, c.want)
		}
	}
	// The time of day must not matter.
	late := time.Date(2026, 4, 2, 23, 59, 0, 0, time.UTC)
	if got := AgeYears(d(2015, 4, 2), late); got != 11 {
		t.Errorf("time of day leaked into age: %v", got)
	}
}

var boy = HeightProfile{Sex: "M", BirthDate: d(2015, 1, 1)}

func TestReferenceHeight(t *testing.T) {
	cases := []struct {
		name string
		sex  string
		age  float64
		want float64
	}{
		{"boy at birth", "M", 0, 49.8842},
		{"negative age uses the first value", "M", -1, 49.8842},
		{"boy 61 months", "M", 61.0 / 12, 110.2647},
		{"boy halfway between months 61 and 62", "M", 61.5 / 12, 110.53265},
		{"boy 10 years", "M", 10, 137.7795},
		{"girl 8 years", "F", 8, 126.5558},
		{"boy 19 years (end of table)", "M", 19, 176.5432},
		{"girl 19 years (end of table)", "F", 19, 163.1548},
		{"boy 30 years: adult asymptote", "M", 30, 176.5432},
		{"unknown sex", "X", 10, 0},
	}
	for _, c := range cases {
		if got := ReferenceHeight(c.sex, c.age); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: ReferenceHeight(%q, %v) = %v, want %v", c.name, c.sex, c.age, got, c.want)
		}
	}
	for _, sex := range []string{"M", "F"} {
		prev := 0.0
		for age := 0.0; age <= 25; age += 0.05 {
			h := ReferenceHeight(sex, age)
			if h < prev {
				t.Fatalf("%s: reference height falls from %v to %v at age %.2f", sex, prev, h, age)
			}
			prev = h
		}
	}
	// WHO measures length lying down below 2 years and height standing from 2: the table's one visible step.
	if step := ReferenceHeight("M", 25.0/12) - ReferenceHeight("M", 24.0/12); step <= 0 || step > 1 {
		t.Errorf("height step at 24 months = %v cm", step)
	}
}

func TestEmbeddedHeightTable(t *testing.T) {
	tab := heightRef.get()
	for _, sex := range []string{"M", "F"} {
		if got := len(tab.rows[sex]); got != 229 { // months 0..228
			t.Errorf("%s rows = %d, want 229", sex, got)
		}
	}
	if tab.firstMonth != 0 {
		t.Errorf("first month = %d", tab.firstMonth)
	}
	// WHO's own +2 SD column for boys at 10 years (month 120) is not pinned here; the SD columns were
	// verified against L/M/S when the data were converted (see data/README.md).
	if p, ok := tab.at("M", 61); !ok || p.L != 1 || p.M != 110.2647 || p.S != 0.04164 {
		t.Errorf("boys month 61: %+v", p)
	}
}

func TestHeightZRoundTrip(t *testing.T) {
	for _, age := range []float64{0.5, 3, 10, 15.5, 19, 40} {
		z, ok := heightZ("F", age, ReferenceHeight("F", age))
		if !ok || math.Abs(z) > 1e-12 {
			t.Errorf("z of the median at %v y = %v", age, z)
		}
		for _, want := range []float64{-2, 0.7, 2.5} {
			cm, _ := heightFromZ("F", age, want)
			if got, _ := heightZ("F", age, cm); math.Abs(got-want) > 1e-9 {
				t.Errorf("age %v: z %v -> %v cm -> z %v", age, want, cm, got)
			}
		}
	}
}

func TestHeightAt(t *testing.T) {
	// Expected numbers were worked out independently from the WHO table (z-score = (cm/M-1)/S at the age
	// of each record; the z-score is interpolated or faded; the height is M*(1+S*z) at the target age).
	logs := []HeightPoint{{d(2023, 1, 1), 130}, {d(2025, 1, 1), 145}} // boy aged 8.0 and 10.0 years: z = 0.4842, 1.1329
	type want struct {
		cm  float64
		src HeightSource
	}
	cases := []struct {
		name string
		p    HeightProfile
		logs []HeightPoint
		at   time.Time
		want want
	}{
		{"no records: reference for the age", boy, nil, d(2025, 1, 1), want{137.7795, HeightEstimated}},
		{"record on the day is measured", boy, logs, d(2025, 1, 1), want{145, HeightMeasured}},
		{"3 days from a record is still measured", boy, logs, d(2025, 1, 4), want{145, HeightMeasured}},
		{"between records follows the curve, not a straight line", boy, logs, d(2024, 1, 1), want{137.4233525637898, HeightEstimated}},
		{"after the last record: position fades 10 %/year", boy, logs, d(2027, 1, 1), want{155.6537214575694, HeightEstimated}},
		{"before the first record: first position kept", boy, logs, d(2021, 1, 1), want{118.33654426981855, HeightEstimated}},
		{"unsorted records", boy, []HeightPoint{logs[1], logs[0]}, d(2024, 1, 1), want{137.4233525637898, HeightEstimated}},
	}
	for _, c := range cases {
		got, ok := HeightAt(c.p, c.logs, c.at)
		if !ok || got.Source != c.want.src || math.Abs(got.Cm-c.want.cm) > 1e-6 {
			t.Errorf("%s: got (%+v, %v), want %+v", c.name, got, ok, c.want)
		}
	}
	// 4 days from a record is no longer "measured", but the estimate is still within a few mm of it.
	if got, ok := HeightAt(boy, logs, d(2025, 1, 5)); !ok || got.Source != HeightEstimated || math.Abs(got.Cm-145) > 0.3 {
		t.Errorf("4 days after a record: %+v", got)
	}
	if _, ok := HeightAt(HeightProfile{Sex: "", BirthDate: d(2015, 1, 1)}, nil, d(2025, 1, 1)); ok {
		t.Error("no records and no reference sex must be unknown")
	}
}

func TestHeightAtAdult(t *testing.T) {
	man := HeightProfile{Sex: "M", BirthDate: d(1985, 3, 2)}
	logs := []HeightPoint{{d(2020, 1, 1), 180}, {d(2024, 1, 1), 182}}
	cases := []struct {
		name string
		at   time.Time
		want float64
	}{
		{"between records: linear by days", d(2022, 1, 1), 180 + 2*731.0/1461},
		{"after the last record: unchanged", d(2030, 1, 1), 182},
		{"before the first record: unchanged", d(2010, 1, 1), 180},
	}
	for _, c := range cases {
		got, ok := HeightAt(man, logs, c.at)
		if !ok || got.Source != HeightEstimated || math.Abs(got.Cm-c.want) > 1e-6 {
			t.Errorf("%s: got %+v, want %v", c.name, got, c.want)
		}
	}
	// No record at all: only the population reference exists, and it is marked as an estimate.
	got, ok := HeightAt(man, nil, d(2022, 1, 1))
	if !ok || got.Source != HeightEstimated || got.Cm != 176.5432 {
		t.Errorf("adult without records: %+v", got)
	}
}

func TestHeightAtStaysSane(t *testing.T) {
	// A girl who was far above the curve at 18.9 years: after 19 the curve is flat and her fading position would
	// "shrink" her; the estimate never goes below the last measurement.
	girl := HeightProfile{Sex: "F", BirthDate: d(2000, 1, 1)}
	logs := []HeightPoint{{d(2018, 12, 1), 185}}
	got, _ := HeightAt(girl, logs, d(2022, 1, 1))
	if got.Cm != 185 {
		t.Errorf("shrunk to %v", got.Cm)
	}
	// Between records the estimate stays between the two measured heights, even if the curve says otherwise.
	child := HeightProfile{Sex: "M", BirthDate: d(2015, 1, 1)}
	pair := []HeightPoint{{d(2023, 1, 1), 130}, {d(2024, 1, 1), 130.2}} // barely any growth in a year
	for day := 10; day < 360; day += 70 {
		got, _ := HeightAt(child, pair, d(2023, 1, 1).AddDate(0, 0, day))
		if got.Cm < 130-1e-9 || got.Cm > 130.2+1e-9 {
			t.Errorf("day %d: %v outside the measured range", day, got.Cm)
		}
	}
	// A measurement taken before birth, or a date before birth, must not break anything.
	if got, ok := HeightAt(child, []HeightPoint{{d(2014, 1, 1), 100}}, d(2013, 1, 1)); !ok || got.Cm <= 0 {
		t.Errorf("before birth: %+v %v", got, ok)
	}
	// Growth follows from the date of birth: someone who was 19 or older at the last record keeps that height.
	adult := HeightProfile{Sex: "M", BirthDate: d(2000, 1, 1)}
	if got, _ := HeightAt(adult, []HeightPoint{{d(2019, 6, 1), 178}}, d(2027, 1, 1)); got.Cm != 178 {
		t.Errorf("adult extrapolated to %v", got.Cm)
	}
	// ... while a child is extrapolated along the curve.
	kid := HeightProfile{Sex: "M", BirthDate: d(2015, 1, 1)}
	if got, _ := HeightAt(kid, []HeightPoint{{d(2023, 1, 1), 130}}, d(2027, 1, 1)); got.Cm <= 130 {
		t.Errorf("child not extrapolated: %v", got.Cm)
	}
}

func f(v float64) *float64 { return &v }
func i(v int) *int         { return &v }

func TestComputeAdultMale(t *testing.T) {
	// 40-year-old man, 80 kg, 180 cm, 500 Ω. Values worked out by hand:
	//   Ht²/R = 32400/500 = 64.8
	//   FFM (Sun)     = -10.678 + 0.652*64.8 + 0.262*80 + 0.015*500 = 60.0316
	//   muscle (Janssen) = 64.8*0.401 + 3.825 - 0.071*40 + 5.102   = 32.0718
	r := Compute(Input{Sex: "M", AgeYears: 40, WeightKg: 80, HeightCm: f(180), ImpedanceOhm: i(500)})
	near(t, "BMI", r.BMI, 24.6914, 1e-3)
	near(t, "ideal weight", r.IdealWeightKg, 71.28, 1e-9)
	near(t, "BMR", r.BMRKcal, 10*80+6.25*180-5*40+5, 1e-9)
	near(t, "LBM", r.LBMKg, 60.0316, 1e-3)
	near(t, "fat kg", r.BodyFatKg, 19.9684, 1e-3)
	near(t, "fat %", r.BodyFatPct, 24.9605, 1e-3)
	near(t, "water %", r.WaterPct, 0.732*60.0316/80*100, 1e-3)
	near(t, "bone kg", r.BoneKg, 0.05*60.0316, 1e-3)
	near(t, "protein %", r.ProteinPct, (60.0316*(1-0.732-0.05))/80*100, 1e-3)
	near(t, "muscle kg", r.MuscleKg, 32.0718, 1e-3)
	near(t, "muscle %", r.MusclePct, 32.0718/80*100, 1e-3)
	isNil(t, "BMI percentile", r.BMIPercentile)
}

func TestComputeAdultFemale(t *testing.T) {
	// 30-year-old woman, 60 kg, 165 cm, 560 Ω.
	//   Ht²/R = 27225/560 = 48.616071
	//   FFM = -9.529 + 0.696*48.616071 + 0.168*60 + 0.016*560 = 43.3478
	r := Compute(Input{Sex: "F", AgeYears: 30, WeightKg: 60, HeightCm: f(165), ImpedanceOhm: i(560)})
	near(t, "BMI", r.BMI, 22.0386, 1e-3)
	near(t, "BMR", r.BMRKcal, 10*60+6.25*165-5*30-161, 1e-9)
	near(t, "LBM", r.LBMKg, 43.3478, 1e-3)
	near(t, "fat %", r.BodyFatPct, 27.7537, 1e-3)
	near(t, "muscle kg", r.MuscleKg, 48.616071*0.401+0-0.071*30+5.102, 1e-3)
}

func TestComputeWithoutImpedance(t *testing.T) {
	r := Compute(Input{Sex: "M", AgeYears: 40, WeightKg: 80, HeightCm: f(180)})
	near(t, "BMI", r.BMI, 24.6914, 1e-3)
	near(t, "ideal weight", r.IdealWeightKg, 71.28, 1e-9)
	near(t, "BMR", r.BMRKcal, 1730, 1e-9)
	for name, v := range map[string]*float64{"fat%": r.BodyFatPct, "fat kg": r.BodyFatKg, "LBM": r.LBMKg, "water": r.WaterPct,
		"bone": r.BoneKg, "protein": r.ProteinPct, "muscle kg": r.MuscleKg, "muscle %": r.MusclePct} {
		isNil(t, name, v)
	}
}

func TestComputeWithoutHeight(t *testing.T) {
	// Adult: nothing depends on weight alone except... nothing (Mifflin needs height).
	r := Compute(Input{Sex: "M", AgeYears: 40, WeightKg: 80, ImpedanceOhm: i(500)})
	isNil(t, "BMI", r.BMI)
	isNil(t, "BMR", r.BMRKcal)
	isNil(t, "fat %", r.BodyFatPct)
	// Child: Schofield needs weight only.
	r = Compute(Input{Sex: "M", AgeYears: 12, WeightKg: 40})
	near(t, "child BMR", r.BMRKcal, 17.686*40+658.2, 1e-9)
}

func TestComputeBMRBands(t *testing.T) {
	cases := []struct {
		sex  string
		age  float64
		w    float64
		want float64
	}{
		{"M", 2, 12, 59.512*12 - 30.4},
		{"M", 8, 25, 22.706*25 + 504.3},
		{"M", 12, 40, 1365.64},
		{"F", 2, 12, 58.317*12 - 31.1},
		{"F", 8, 25, 993.775},
		{"F", 15, 50, 1361.8},
	}
	for _, c := range cases {
		r := Compute(Input{Sex: c.sex, AgeYears: c.age, WeightKg: c.w})
		near(t, "Schofield "+c.sex, r.BMRKcal, c.want, 1e-9)
	}
	// 18 is the switch to Mifflin-St Jeor (which needs a height).
	r := Compute(Input{Sex: "F", AgeYears: 18, WeightKg: 60, HeightCm: f(165)})
	near(t, "Mifflin at 18", r.BMRKcal, 600+6.25*165-5*18-161, 1e-9)
}

func TestComputeChildren(t *testing.T) {
	// 8 years: no validated impedance equation -> no composition, but BMI and BMR.
	r := Compute(Input{Sex: "M", AgeYears: 8, WeightKg: 28, HeightCm: f(130), ImpedanceOhm: i(700)})
	near(t, "BMI", r.BMI, 28/1.69, 1e-9)
	near(t, "BMR", r.BMRKcal, 22.706*28+504.3, 1e-9)
	isNil(t, "fat %", r.BodyFatPct)
	isNil(t, "muscle", r.MuscleKg)

	// 14 years: fat-free mass (Sun covers 12+) but no skeletal muscle (Janssen is for adults).
	r = Compute(Input{Sex: "F", AgeYears: 14, WeightKg: 50, HeightCm: f(160), ImpedanceOhm: i(650)})
	if r.LBMKg == nil || r.BodyFatPct == nil {
		t.Fatalf("14-year-old should get fat-free mass: %+v", r)
	}
	isNil(t, "muscle", r.MuscleKg)
	// A child's ideal weight is the WHO median BMI for the age, not the adult BMI 22.
	median, ok := medianBMI("F", 14)
	if !ok || math.Abs(median-22) < 1 {
		t.Fatalf("median BMI of a 14-year-old girl = %v (%v)", median, ok)
	}
	near(t, "child ideal weight", r.IdealWeightKg, median*1.6*1.6, 1e-9)
}

func TestComputeRejectsImplausibleImpedance(t *testing.T) {
	in := Input{Sex: "M", AgeYears: 40, WeightKg: 80, HeightCm: f(180)}
	for _, ohm := range []int{0, 50, 5000} { // out of plausible range
		in.ImpedanceOhm = i(ohm)
		r := Compute(in)
		isNil(t, fmt.Sprintf("fat%% at %d ohm", ohm), r.BodyFatPct)
		near(t, "BMI still computed", r.BMI, 24.6914, 1e-3)
		near(t, "BMR still computed", r.BMRKcal, 1730, 1e-9)
	}
	// In range, but giving an impossible body fat (fat-free mass above body weight).
	in.ImpedanceOhm = i(150) // Ht²/R = 216 -> FFM >> 80 kg
	r := Compute(in)
	isNil(t, "fat% from absurd impedance", r.BodyFatPct)
	isNil(t, "LBM from absurd impedance", r.LBMKg)
	near(t, "BMI still computed", r.BMI, 24.6914, 1e-3)
}

func TestComputeInvalidInput(t *testing.T) {
	for name, in := range map[string]Input{
		"no weight":    {Sex: "M", AgeYears: 30, HeightCm: f(180)},
		"negative age": {Sex: "M", AgeYears: -1, WeightKg: 70, HeightCm: f(180)},
		"unknown sex":  {Sex: "", AgeYears: 30, WeightKg: 70, HeightCm: f(180)},
		"zero height":  {Sex: "M", AgeYears: 30, WeightKg: 70, HeightCm: f(0)},
	} {
		r := Compute(in)
		if name == "zero height" {
			isNil(t, name+" BMI", r.BMI)
			continue
		}
		if r.BMI != nil || r.BMRKcal != nil || r.BodyFatPct != nil {
			t.Errorf("%s: expected empty result, got %+v", name, r)
		}
	}
}

// A corrected weight flows through every derived value: calibrating the scale
// changes BMI and body composition, not just the weight shown.
func TestCorrectedWeightDrivesMetrics(t *testing.T) {
	raw := 82.0
	cal := Calibration{OffsetKg: -2, ScaleFactor: 1}
	h := f(180)
	a := Compute(Input{Sex: "M", AgeYears: 40, WeightKg: raw, HeightCm: h, ImpedanceOhm: i(500)})
	b := Compute(Input{Sex: "M", AgeYears: 40, WeightKg: cal.Apply(raw), HeightCm: h, ImpedanceOhm: i(500)})
	near(t, "BMI from corrected weight", b.BMI, 80/3.24, 1e-9)
	if *a.BMI <= *b.BMI || *a.BMRKcal <= *b.BMRKcal {
		t.Error("uncorrected weight should give larger BMI and BMR")
	}
	near(t, "BMR from corrected weight", b.BMRKcal, 1730, 1e-9)
}

// --- WHO LMS machinery (synthetic table; the embedded one holds real data) ---

func useTable(t *testing.T, tab lmsTable) {
	t.Helper()
	bmiRef.once.Do(func() {})
	old := bmiRef.t
	bmiRef.t = tab
	t.Cleanup(func() { bmiRef.t = old })
}

func TestLMSZScore(t *testing.T) {
	if z := (lms{1, 10, 0.1}).zScore(11); math.Abs(z-1) > 1e-12 {
		t.Errorf("L=1: z = %v", z)
	}
	if z := (lms{-1.5, 16, 0.1}).zScore(16); z != 0 {
		t.Errorf("median: z = %v", z)
	}
	// L=0: z = ln(x/M)/S
	if z := (lms{0, 10, 0.1}).zScore(10 * math.Exp(0.2)); math.Abs(z-2) > 1e-12 {
		t.Errorf("L=0: z = %v", z)
	}
	// L=-1: z = ((x/M)^-1 - 1) / (-1*S); x = M/(1-0.1*1) -> (0.9-1)/(-0.1) = 1
	if z := (lms{-1, 10, 0.1}).zScore(10 / 0.9); math.Abs(z-1) > 1e-12 {
		t.Errorf("L=-1: z = %v", z)
	}
	// Tails: the value at exactly +3 SD scores 3, and beyond it grows linearly in SD2-SD3 units.
	p := lms{-1.2, 17, 0.12}
	sd3, sd2 := p.sdValue(3), p.sdValue(2)
	if z := p.zScore(sd3); math.Abs(z-3) > 1e-9 {
		t.Errorf("sd3 value scores %v", z)
	}
	if z := p.zScore(sd3 + (sd3 - sd2)); math.Abs(z-4) > 1e-9 {
		t.Errorf("one tail unit beyond +3 scores %v, want 4", z)
	}
	n3, n2 := p.sdValue(-3), p.sdValue(-2)
	if z := p.zScore(n3 - (n2 - n3)); math.Abs(z+4) > 1e-9 {
		t.Errorf("one tail unit below -3 scores %v, want -4", z)
	}
	if got := normalCDF(0); got != 0.5 {
		t.Errorf("CDF(0) = %v", got)
	}
	if got := normalCDF(1.959964); math.Abs(got-0.975) > 1e-6 {
		t.Errorf("CDF(1.96) = %v", got)
	}
}

func TestBMIForAgeWithTable(t *testing.T) {
	// Synthetic reference: a boy's median BMI rises from 15 (month 60) to 17 (month 72) with L=1, S=0.1.
	rows := make([]lms, 13)
	for k := range rows {
		rows[k] = lms{1, 15 + float64(k)/6, 0.1}
	}
	useTable(t, lmsTable{firstMonth: 60, rows: map[string][]lms{"M": rows}})

	// Age 5.5 y = month 66 -> M = 16.
	r := Compute(Input{Sex: "M", AgeYears: 5.5, WeightKg: 16 * 1.1 * 1.1, HeightCm: f(110)}) // BMI = 16
	near(t, "BMI", r.BMI, 16, 1e-9)
	near(t, "z at median", r.BMIZScore, 0, 1e-9)
	near(t, "percentile at median", r.BMIPercentile, 50, 1e-9)
	near(t, "child ideal weight = median BMI * h²", r.IdealWeightKg, 16*1.1*1.1, 1e-9)

	// BMI = 17.6 with M=16, S=0.1, L=1 -> z = 1 -> 84.13th percentile.
	r = Compute(Input{Sex: "M", AgeYears: 5.5, WeightKg: 17.6 * 1.1 * 1.1, HeightCm: f(110)})
	near(t, "z", r.BMIZScore, 1, 1e-9)
	near(t, "percentile", r.BMIPercentile, 84.1345, 1e-3)

	// Interpolation between months: age 5.25 y = month 63 -> M = 15.5.
	r = Compute(Input{Sex: "M", AgeYears: 5.25, WeightKg: 15.5 * 1.1 * 1.1, HeightCm: f(110)})
	near(t, "interpolated median", r.BMIPercentile, 50, 1e-9)

	// Outside the table or for the other sex: nothing.
	for _, in := range []Input{
		{Sex: "M", AgeYears: 4.5, WeightKg: 16, HeightCm: f(100)},
		{Sex: "M", AgeYears: 6.5, WeightKg: 16, HeightCm: f(100)},
		{Sex: "F", AgeYears: 5.5, WeightKg: 16, HeightCm: f(100)},
	} {
		r := Compute(in)
		isNil(t, "percentile", r.BMIPercentile)
		near(t, "BMI still there", r.BMI, in.WeightKg/(*in.HeightCm/100*(*in.HeightCm/100)), 1e-9)
	}
	// Adults never get a percentile, whatever the table says.
	r = Compute(Input{Sex: "M", AgeYears: 30, WeightKg: 80, HeightCm: f(180)})
	isNil(t, "adult percentile", r.BMIPercentile)
}

func TestParseLMS(t *testing.T) {
	tab := parseLMS("sex,month,L,M,S\nM,61,-1.0,15.0,0.1\nM,62,-1.1,15.1,0.1\nM,63,-1.2,15.2,0.1\nF,61,-1,14,0.1\nF,63,-1,14.2,0.1\nM,bad,x,y,z\n")
	if got := len(tab.rows["M"]); got != 3 {
		t.Fatalf("male rows = %d", got)
	}
	if _, ok := tab.rows["F"]; ok {
		t.Error("a table with a gap must be rejected for that sex")
	}
	p, ok := tab.at("M", 61.5)
	if !ok || math.Abs(p.M-15.05) > 1e-9 || math.Abs(p.L+1.05) > 1e-9 {
		t.Errorf("interpolation: %+v %v", p, ok)
	}
	if _, ok := tab.at("M", 60.9); ok {
		t.Error("below the first month must be unknown")
	}
	if _, ok := tab.at("M", 63.1); ok {
		t.Error("above the last month must be unknown")
	}
	if p, ok := tab.at("M", 63); !ok || p.M != 15.2 {
		t.Errorf("last month: %+v %v", p, ok)
	}
	if empty := parseLMS(""); len(empty.rows) != 0 {
		t.Error("empty source must give an empty table")
	}
}

// --- the embedded WHO table (values pinned to the downloaded WHO files) ---

func TestEmbeddedWHOTable(t *testing.T) {
	lmsTab := bmiRef.get()
	for _, sex := range []string{"M", "F"} {
		if got := len(lmsTab.rows[sex]); got != 168 { // months 61..228
			t.Fatalf("%s rows = %d, want 168", sex, got)
		}
	}
	if lmsTab.firstMonth != 61 {
		t.Fatalf("first month = %d", lmsTab.firstMonth)
	}
	boy, ok := lmsTab.at("M", 61)
	if !ok || boy.L != -0.7387 || boy.M != 15.2641 || boy.S != 0.0839 {
		t.Errorf("boys month 61: %+v", boy)
	}
	// WHO's own +2 SD and +3 SD columns for boys at month 61.
	if got := boy.sdValue(2); math.Abs(got-18.259) > 1e-3 {
		t.Errorf("sd2 = %v, want 18.259", got)
	}
	if got := boy.sdValue(3); math.Abs(got-20.166) > 1e-3 {
		t.Errorf("sd3 = %v, want 20.166", got)
	}
	if girl, ok := lmsTab.at("F", 228); !ok || girl.M != 21.4269 {
		t.Errorf("girls month 61: %+v", girl)
	}
	// The median BMI rises from childhood to adolescence for both sexes.
	for _, sex := range []string{"M", "F"} {
		young, _ := medianBMI(sex, 5.5)
		old, _ := medianBMI(sex, 18.5)
		if !(young > 14 && young < 17 && old > 20 && old < 23) {
			t.Errorf("%s median BMI %v at 5.5 y, %v at 18.5 y", sex, young, old)
		}
	}
	// Whole pipeline with the real table: a boy of exactly 61 months whose BMI is the WHO +2 SD value.
	h := 110.0
	r := Compute(Input{Sex: "M", AgeYears: 61.0 / 12, WeightKg: 18.259 * (h / 100) * (h / 100), HeightCm: &h})
	near(t, "z at +2 SD", r.BMIZScore, 2, 1e-3)
	near(t, "percentile at +2 SD", r.BMIPercentile, 97.725, 1e-2)
	near(t, "child ideal weight", r.IdealWeightKg, 15.2641*1.21, 1e-9)
	// 19 and older, and under 5 years: no percentile.
	for _, age := range []float64{4.9, 19.0} {
		isNil(t, fmt.Sprintf("percentile at %v y", age), Compute(Input{Sex: "M", AgeYears: age, WeightKg: 40, HeightCm: &h}).BMIPercentile)
	}
}

func TestReferenceBMI(t *testing.T) {
	if v, ok := ReferenceBMI("M", 30); !ok || v != 22 {
		t.Errorf("adult: %v %v", v, ok)
	}
	want, _ := medianBMI("F", 12)
	if v, ok := ReferenceBMI("F", 12); !ok || v != want || v < 14 || v > 22 {
		t.Errorf("child: %v %v (median %v)", v, ok, want)
	}
	if _, ok := ReferenceBMI("M", 3); ok {
		t.Error("under 5 years there is no WHO BMI table")
	}
	if _, ok := ReferenceBMI("X", 30); ok {
		t.Error("unknown sex")
	}
}

func TestReferenceBMIBand(t *testing.T) {
	lo, hi, ok := ReferenceBMIBand("M", 30)
	if !ok || lo != 18.5 || hi != 25 {
		t.Errorf("adult: %v %v %v", lo, hi, ok)
	}
	for _, sex := range []string{"M", "F"} {
		lo, hi, ok := ReferenceBMIBand(sex, 10)
		med, _ := ReferenceBMI(sex, 10)
		if !ok || !(lo < med && med < hi) || lo < 11 || hi > 30 {
			t.Errorf("%s 10 years: %v %v median %v", sex, lo, hi, med)
		}
		// the percentiles are 5 and 95: the z-scores of the edges are -/+1.645
		if z, _, _ := bmiForAge(sex, 10, hi); z < 1.6 || z > 1.7 {
			t.Errorf("%s: z of the upper edge %v", sex, z)
		}
	}
	// the sexes differ (girls' and boys' tables are separate)
	mlo, mhi, _ := ReferenceBMIBand("M", 15)
	flo, fhi, _ := ReferenceBMIBand("F", 15)
	if mlo == flo && mhi == fhi {
		t.Error("the band must depend on sex")
	}
	if _, _, ok := ReferenceBMIBand("M", 3); ok {
		t.Error("under 5 years")
	}
	if _, _, ok := ReferenceBMIBand("", 12); ok {
		t.Error("unknown sex")
	}
}

func TestHeightPercentileAndBand(t *testing.T) {
	for _, sex := range []string{"M", "F"} {
		med := ReferenceHeight(sex, 10)
		if pc, ok := HeightPercentile(sex, 10, med); !ok || pc < 49.5 || pc > 50.5 {
			t.Errorf("%s: the median height is the 50th percentile, got %v %v", sex, pc, ok)
		}
		lo, hi, ok := ReferenceHeightBand(sex, 10)
		if !ok || !(lo < med && med < hi) {
			t.Fatalf("%s band: %v %v %v", sex, lo, hi, ok)
		}
		if pc, _ := HeightPercentile(sex, 10, lo); pc < 2.5 || pc > 3.5 {
			t.Errorf("%s: lower edge percentile %v", sex, pc)
		}
		if pc, _ := HeightPercentile(sex, 10, hi); pc < 96.5 || pc > 97.5 {
			t.Errorf("%s: upper edge percentile %v", sex, pc)
		}
		if a, _ := HeightPercentile(sex, 10, med+5); a <= 50 {
			t.Errorf("taller than the median must be above the 50th: %v", a)
		}
	}
	if _, ok := HeightPercentile("M", 25, 180); ok {
		t.Error("no percentile for adults")
	}
	// adults: the range of the 19-year-olds, flat
	alo, ahi, ok := ReferenceHeightBand("M", 25)
	blo, bhi, _ := ReferenceHeightBand("M", 40)
	if !ok || alo != blo || ahi != bhi || alo < 150 || ahi > 200 {
		t.Errorf("adult band: %v %v %v", alo, ahi, ok)
	}
	if st, ok := HeightRangeStatus("M", 25, 140); !ok || st != HeightBelow {
		t.Errorf("adult far below: %v", st)
	}
	if st, _ := HeightRangeStatus("M", 25, 178); st != HeightWithin {
		t.Errorf("adult within: %v", st)
	}
	if st, _ := HeightRangeStatus("M", 25, 210); st != HeightAbove {
		t.Errorf("adult above: %v", st)
	}
	if _, ok := HeightPercentile("X", 10, 140); ok {
		t.Error("unknown sex")
	}
	// boys and girls differ at the same height and age
	m, _ := HeightPercentile("M", 14, 160)
	f, _ := HeightPercentile("F", 14, 160)
	if m == f {
		t.Error("the percentile must depend on sex")
	}
}

func TestHeightRangeStatusForChildren(t *testing.T) {
	med := ReferenceHeight("F", 9)
	lo, hi, _ := ReferenceHeightBand("F", 9)
	cases := []struct {
		cm   float64
		want string
	}{{med, HeightWithin}, {lo + 0.1, HeightWithin}, {hi - 0.1, HeightWithin}, {lo - 0.5, HeightBelow}, {hi + 0.5, HeightAbove}}
	for _, c := range cases {
		if got, ok := HeightRangeStatus("F", 9, c.cm); !ok || got != c.want {
			t.Errorf("%.1f cm: %q, want %q (range %.1f-%.1f)", c.cm, got, c.want, lo, hi)
		}
	}
	if _, ok := HeightRangeStatus("F", 9, 0); ok {
		t.Error("no height")
	}
	if _, ok := HeightRangeStatus("", 9, 130); ok {
		t.Error("no sex")
	}
}
