package metrics

import (
	_ "embed"
	"encoding/csv"
	"math"
	"strconv"
	"strings"
	"sync"
)

// BMI-for-age of children and adolescents by the WHO Growth Reference
// 5-19 years (de Onis et al. 2007): the LMS method. The table (one row per
// month of age) lives in data/who_bmi_for_age.csv with the columns
// sex,month,L,M,S.

//go:embed data/who_bmi_for_age.csv
var whoBMICSV string

// Height-for-age: WHO Child Growth Standards 0-5 years (2006) joined with the
// Growth Reference 5-19 years (2007), one row per month of age (0-228).
//
//go:embed data/who_height_for_age.csv
var whoHeightCSV string

type lms struct{ L, M, S float64 }

// lmsTable maps sex ("M"/"F") to rows indexed by month of age minus firstMonth.
type lmsTable struct {
	firstMonth int
	rows       map[string][]lms
}

// refTable is an embedded reference table, parsed on first use.
type refTable struct {
	once sync.Once
	src  string
	t    lmsTable
}

func (r *refTable) get() lmsTable {
	r.once.Do(func() { r.t = parseLMS(r.src) })
	return r.t
}

var (
	bmiRef    = &refTable{src: whoBMICSV}
	heightRef = &refTable{src: whoHeightCSV}
)

func parseLMS(src string) lmsTable {
	t := lmsTable{rows: map[string][]lms{}}
	recs, err := csv.NewReader(strings.NewReader(src)).ReadAll()
	if err != nil {
		return t
	}
	first := math.MaxInt
	byMonth := map[string]map[int]lms{}
	for _, r := range recs {
		if len(r) != 5 || r[0] == "sex" {
			continue
		}
		month, e0 := strconv.Atoi(r[1])
		l, e1 := strconv.ParseFloat(r[2], 64)
		m, e2 := strconv.ParseFloat(r[3], 64)
		s, e3 := strconv.ParseFloat(r[4], 64)
		if e0 != nil || e1 != nil || e2 != nil || e3 != nil || (r[0] != "M" && r[0] != "F") {
			continue
		}
		if byMonth[r[0]] == nil {
			byMonth[r[0]] = map[int]lms{}
		}
		byMonth[r[0]][month] = lms{l, m, s}
		first = min(first, month)
	}
	for sex, months := range byMonth {
		last := first
		for m := range months {
			last = max(last, m)
		}
		rows := make([]lms, 0, last-first+1)
		for m := first; m <= last; m++ {
			v, ok := months[m]
			if !ok { // a gap invalidates the table for this sex
				rows = nil
				break
			}
			rows = append(rows, v)
		}
		if rows != nil {
			t.rows[sex] = rows
		}
	}
	t.firstMonth = first
	return t
}

// at interpolates the LMS parameters linearly for an age in months.
func (t lmsTable) at(sex string, ageMonths float64) (lms, bool) {
	rows := t.rows[sex]
	if len(rows) == 0 {
		return lms{}, false
	}
	x := ageMonths - float64(t.firstMonth)
	if x < 0 || x > float64(len(rows)-1) {
		return lms{}, false
	}
	i := int(math.Floor(x))
	if i == len(rows)-1 {
		return rows[i], true
	}
	f := x - float64(i)
	a, b := rows[i], rows[i+1]
	return lms{a.L + (b.L-a.L)*f, a.M + (b.M-a.M)*f, a.S + (b.S-a.S)*f}, true
}

// atClamped is at() for an age outside the table clamped to its first or last month.
func (t lmsTable) atClamped(sex string, ageMonths float64) (lms, bool) {
	rows := t.rows[sex]
	if len(rows) == 0 {
		return lms{}, false
	}
	lo, hi := float64(t.firstMonth), float64(t.firstMonth+len(rows)-1)
	return t.at(sex, min(max(ageMonths, lo), hi))
}

// sdValue is the value at k standard deviations: M(1+LSk)^(1/L).
func (p lms) sdValue(k float64) float64 {
	if math.Abs(p.L) < 1e-9 {
		return p.M * math.Exp(p.S*k)
	}
	return p.M * math.Pow(1+p.L*p.S*k, 1/p.L)
}

// zScore is the LMS z-score of x; beyond ±3 SD it uses WHO's adjustment
// (linear in x, with the distance between the ±2 and ±3 SD values as unit)
// so that extreme values do not produce absurd scores.
func (p lms) zScore(x float64) float64 {
	z := p.zPlain(x)
	switch {
	case z > 3:
		sd3, sd2 := p.sdValue(3), p.sdValue(2)
		return 3 + (x-sd3)/(sd3-sd2)
	case z < -3:
		sd3, sd2 := p.sdValue(-3), p.sdValue(-2)
		return -3 + (x-sd3)/(sd2-sd3)
	}
	return z
}

// zPlain is the LMS z-score without the tail adjustment (used for height).
func (p lms) zPlain(x float64) float64 {
	if math.Abs(p.L) < 1e-9 {
		return math.Log(x/p.M) / p.S
	}
	return (math.Pow(x/p.M, p.L) - 1) / (p.L * p.S)
}

// normalCDF is the standard normal cumulative distribution.
func normalCDF(z float64) float64 { return 0.5 * math.Erfc(-z/math.Sqrt2) }

// Ages (years) for which the WHO 2007 reference exists.
const (
	whoMinAgeYears = 5.0
	whoMaxAgeYears = 19.0
)

// medianBMI returns the median BMI-for-age (WHO) and whether it is known.
func medianBMI(sex string, ageYears float64) (float64, bool) {
	p, ok := bmiRef.get().at(sex, ageYears*12)
	return p.M, ok
}

// ReferenceBMI is the BMI to compare a person of this sex and age with: the
// median BMI-for-age of the WHO reference for 5 to under 19 years, 22 for
// adults (the same basis as the ideal weight). ok is false where there is no
// reference (under 5 years, or an unknown sex).
func ReferenceBMI(sex string, ageYears float64) (float64, bool) {
	if sex != "M" && sex != "F" {
		return 0, false
	}
	if ageYears >= adultAge {
		return 22, true
	}
	return medianBMI(sex, ageYears)
}

// Band edges: the 5th and 95th percentile (z = -/+1.645) of the WHO
// BMI-for-age for 5 to under 19 years, the WHO normal range 18.5 to 25 for adults.
const (
	bandZ        = 1.6448536269514722
	adultBMILow  = 18.5
	adultBMIHigh = 25.0
)

// ReferenceBMIBand is the range of BMI usual for a person of this sex and age
// (see the constants above); ok is false where ReferenceBMI has no reference.
func ReferenceBMIBand(sex string, ageYears float64) (lo, hi float64, ok bool) {
	if sex != "M" && sex != "F" {
		return 0, 0, false
	}
	if ageYears >= adultAge {
		return adultBMILow, adultBMIHigh, true
	}
	p, found := bmiRef.get().at(sex, ageYears*12)
	if !found {
		return 0, 0, false
	}
	return p.sdValue(-bandZ), p.sdValue(bandZ), true
}

// bmiForAge returns the WHO BMI-for-age z-score and percentile.
func bmiForAge(sex string, ageYears, bmi float64) (z, percentile float64, ok bool) {
	p, found := bmiRef.get().at(sex, ageYears*12)
	if !found {
		return 0, 0, false
	}
	z = p.zScore(bmi)
	return z, normalCDF(z) * 100, true
}
