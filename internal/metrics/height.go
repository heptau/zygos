package metrics

import (
	"math"
	"sort"
	"time"
)

// HeightPoint is a measured height on a date.
type HeightPoint struct {
	Date time.Time
	Cm   float64
}

// HeightSource tells whether a height was measured or estimated.
type HeightSource string

const (
	HeightMeasured  HeightSource = "measured"  // a record within measuredWithinDays of the date
	HeightEstimated HeightSource = "estimated" // interpolated, extrapolated or taken from the reference curve
)

// HeightProfile is what the estimate needs to know about the person.
type HeightProfile struct {
	Sex       string // "M" or "F"
	BirthDate time.Time
}

// HeightEstimate is the height at a date and where it comes from.
type HeightEstimate struct {
	Cm     float64
	Source HeightSource
}

const (
	// A record this close to the date is used as it is.
	measuredWithinDays = 3

	// After the last record a growing child's position relative to the
	// reference curve (z-score) fades towards the average by this share per
	// year (regression to the mean), and is never taken beyond ±maxTrackedZ.
	zDampingPerYear = 0.10
	maxTrackedZ     = 4.0

	daysPerYear = 365.2425

	// AdultAgeYears is the age from which a person is taken as fully grown: the
	// WHO reference reaches its adult asymptote then. Whether someone still grows
	// follows from the date of birth alone.
	AdultAgeYears = 19.0
)

// ReferenceHeight is the WHO median height (cm) of a child or adult of the
// given sex ("M"/"F") and age in years: linear interpolation between the
// monthly table, the first value for a negative age and the last one (the
// adult asymptote, reached at 19 years) beyond the table. It returns 0 for an
// unknown sex.
func ReferenceHeight(sex string, ageYears float64) float64 {
	p, ok := heightRef.get().atClamped(sex, ageYears*12)
	if !ok {
		return 0
	}
	return p.M
}

// HeightPercentile is the WHO height-for-age percentile (0-100) of a measured
// height; ok is false from the age of AdultAgeYears (the reference ends there)
// or for an unknown sex. Use it for measured heights only: an estimated height
// follows the person's own position on the curve, so its percentile would only
// repeat the last measurement.
func HeightPercentile(sex string, ageYears, cm float64) (float64, bool) {
	if ageYears < 0 || ageYears >= AdultAgeYears || cm <= 0 {
		return 0, false
	}
	z, ok := heightZ(sex, ageYears, cm)
	if !ok {
		return 0, false
	}
	return normalCDF(z) * 100, true
}

// heightBandZ is z for the 3rd and 97th percentile: the usual limits on a
// growth chart, beyond which a child is called unusually short or tall.
const heightBandZ = 1.8807936081512509

// Where a height lies against the usual range.
const (
	HeightBelow  = "below"
	HeightWithin = "within"
	HeightAbove  = "above"
)

// ReferenceHeightBand is the usual range of height for the sex and age: the 3rd
// to the 97th percentile of the WHO height-for-age. From AdultAgeYears the
// reference stops growing, so the range of the 19-year-olds is used, which is
// where adult height is taken to begin. ok is false for an unknown sex.
func ReferenceHeightBand(sex string, ageYears float64) (lo, hi float64, ok bool) {
	if ageYears < 0 {
		return 0, 0, false
	}
	lo, ok = heightFromZ(sex, ageYears, -heightBandZ)
	if !ok {
		return 0, 0, false
	}
	hi, _ = heightFromZ(sex, ageYears, heightBandZ)
	return lo, hi, true
}

// HeightRangeStatus says whether a height is below, within or above the usual
// range for the sex and age (see ReferenceHeightBand).
func HeightRangeStatus(sex string, ageYears, cm float64) (status string, ok bool) {
	lo, hi, ok := ReferenceHeightBand(sex, ageYears)
	if !ok || cm <= 0 {
		return "", false
	}
	switch {
	case cm < lo:
		return HeightBelow, true
	case cm > hi:
		return HeightAbove, true
	}
	return HeightWithin, true
}

// heightZ is the z-score of a height against the WHO reference for the age.
func heightZ(sex string, ageYears, cm float64) (float64, bool) {
	p, ok := heightRef.get().atClamped(sex, ageYears*12)
	if !ok {
		return 0, false
	}
	return p.zPlain(cm), true
}

// heightFromZ is the inverse: the height at a z-score for the age.
func heightFromZ(sex string, ageYears, z float64) (float64, bool) {
	p, ok := heightRef.get().atClamped(sex, ageYears*12)
	if !ok {
		return 0, false
	}
	return p.sdValue(z), true
}

// HeightAt estimates a person's height at a date; ok is false only when
// nothing can be said (no records and no reference for the sex).
//
//   - A record within ±3 days of the date is used as measured.
//   - Between two records the position against the WHO reference curve (the
//     z-score) is interpolated linearly by days and converted back to a height
//     at the age of the date, so the estimate follows the shape of normal
//     growth instead of a straight line. For adults the reference is flat, so
//     this is a plain linear interpolation. The result stays between the two
//     measured heights.
//   - Before the first record: a person younger than 19 keeps the first record's
//     position against the curve (never taller than that record); an adult
//     keeps the first height.
//   - After the last record: an adult keeps the last height; a person who was
//     younger than 19 at that record keeps the last position against the
//     curve, fading towards the average by 10 % per year, and is never
//     shorter than the last measurement.
//
// Whether someone still grows is never entered: it follows from the date of
// birth alone (AdultAgeYears).
//   - Without any record: the reference height for the age and sex.
//
// Records may be given in any order.
func HeightAt(p HeightProfile, logs []HeightPoint, at time.Time) (HeightEstimate, bool) {
	t := dateOnly(at)
	ageAt := AgeYears(p.BirthDate, t)
	est := func(cm float64) (HeightEstimate, bool) {
		return HeightEstimate{Cm: cm, Source: HeightEstimated}, true
	}
	if len(logs) == 0 {
		cm := ReferenceHeight(p.Sex, ageAt)
		if cm == 0 {
			return HeightEstimate{}, false
		}
		return est(cm)
	}

	pts := make([]HeightPoint, len(logs))
	for i, l := range logs {
		pts[i] = HeightPoint{Date: dateOnly(l.Date), Cm: l.Cm}
	}
	sort.SliceStable(pts, func(i, j int) bool { return pts[i].Date.Before(pts[j].Date) })
	days := func(a, b time.Time) float64 { return b.Sub(a).Hours() / 24 }

	for _, pt := range pts {
		if math.Abs(days(pt.Date, t)) <= measuredWithinDays {
			return HeightEstimate{Cm: pt.Cm, Source: HeightMeasured}, true
		}
	}

	// z-score of a record against the reference for the age it was taken at.
	z := func(pt HeightPoint) (float64, bool) {
		v, ok := heightZ(p.Sex, AgeYears(p.BirthDate, pt.Date), pt.Cm)
		return min(max(v, -maxTrackedZ), maxTrackedZ), ok
	}
	first, last := pts[0], pts[len(pts)-1]

	switch {
	case t.Before(first.Date):
		if zf, ok := z(first); ageAt < AdultAgeYears && ok {
			if cm, _ := heightFromZ(p.Sex, ageAt, zf); cm < first.Cm {
				return est(cm)
			}
		}
		return est(first.Cm)

	case t.Before(last.Date):
		i := sort.Search(len(pts), func(i int) bool { return pts[i].Date.After(t) }) - 1
		lo, hi := pts[i], pts[i+1]
		frac := days(lo.Date, t) / days(lo.Date, hi.Date)
		zl, okl := z(lo)
		zh, okh := z(hi)
		if okl && okh {
			if cm, ok := heightFromZ(p.Sex, ageAt, zl+(zh-zl)*frac); ok {
				return est(min(max(cm, min(lo.Cm, hi.Cm)), max(lo.Cm, hi.Cm)))
			}
		}
		return est(lo.Cm + (hi.Cm-lo.Cm)*frac)

	default: // after the last record
		if zl, ok := z(last); AgeYears(p.BirthDate, last.Date) < AdultAgeYears && ok {
			fade := math.Exp(-zDampingPerYear * days(last.Date, t) / daysPerYear)
			if cm, ok := heightFromZ(p.Sex, ageAt, zl*fade); ok {
				return est(max(cm, last.Cm))
			}
		}
		return est(last.Cm)
	}
}
