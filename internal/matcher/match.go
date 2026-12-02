// Package matcher decides whose measurement a weight is, from the weight
// history of the household. It is a pure function (Match); apply.go runs it
// over the database. All weights here are corrected (calibrated) weights.
package matcher

import (
	"math"
	"sort"
	"time"
)

// Config tunes the matcher; zero fields take the defaults of DefaultConfig.
type Config struct {
	// AmbiguityGapKg is how much nearer the matched person must be than
	// every other person (also those outside their tolerance).
	AmbiguityGapKg float64
	// The reference weight of a person is the median of up to RefSamples of
	// their latest measurements from the last RefWindowDays days.
	RefSamples    int
	RefWindowDays float64
	// The tolerance of a person grows by DriftPerDayKg for every day since
	// their last measurement, by at most MaxDriftKg.
	DriftPerDayKg float64
	MaxDriftKg    float64
}

// DefaultConfig returns the default tuning.
func DefaultConfig() Config {
	return Config{AmbiguityGapKg: 1.5, RefSamples: 3, RefWindowDays: 30, DriftPerDayKg: 0.05, MaxDriftKg: 2.0}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.AmbiguityGapKg == 0 {
		c.AmbiguityGapKg = d.AmbiguityGapKg
	}
	if c.RefSamples == 0 {
		c.RefSamples = d.RefSamples
	}
	if c.RefWindowDays == 0 {
		c.RefWindowDays = d.RefWindowDays
	}
	if c.DriftPerDayKg == 0 {
		c.DriftPerDayKg = d.DriftPerDayKg
	}
	if c.MaxDriftKg == 0 {
		c.MaxDriftKg = d.MaxDriftKg
	}
	return c
}

// epsilon absorbs floating-point noise at the boundaries (3.4 - 1.9 is 1.4999999999999998): weights
// have two decimals at best, so a billionth of a kilogram never decides.
const epsilon = 1e-9

// Sample is one already assigned measurement of a person.
type Sample struct {
	At       time.Time
	WeightKg float64 // corrected
}

// Person is a candidate: the tolerance from their profile and their assigned
// measurements, in any order (those after the time being matched are ignored).
type Person struct {
	ID          int64
	ToleranceKg float64
	History     []Sample
}

// Reason says why a measurement was or was not matched.
type Reason string

const (
	ReasonMatched           Reason = "matched"
	ReasonInvalidWeight     Reason = "invalid_weight"
	ReasonNoHistory         Reason = "no_history"         // nobody has an assigned measurement yet
	ReasonNoCandidate       Reason = "no_candidate"       // nobody is within tolerance (a visitor?)
	ReasonAmbiguousMultiple Reason = "ambiguous_multiple" // two or more people are within tolerance
	ReasonAmbiguousClose    Reason = "ambiguous_close"    // one fits, but another person is almost as near
)

// Candidate describes how one person compares with the weight.
type Candidate struct {
	PersonID    int64
	RefKg       float64 // reference weight
	DistanceKg  float64 // |weight - RefKg|
	ToleranceKg float64 // tolerance including the drift since the last measurement
	DaysSince   float64 // days since the person's last measurement
	Within      bool    // DistanceKg <= ToleranceKg
}

// Result is the outcome of Match. PersonID is set only for an automatic
// assignment. Candidates lists everyone with a history, nearest first; the
// GUI uses it to suggest a person for an unassigned measurement.
type Result struct {
	PersonID   *int64
	Reason     Reason
	Candidates []Candidate
}

// Match decides whose measurement a weight taken at a time is.
//
// For each person with an earlier assigned measurement the reference weight
// is the median of their latest (up to three) measurements of the last 30
// days, or, if there are none that recent, their last measurement. The
// person fits if the weight is within tolerance_kg + min(days since their
// last measurement x 0.05, 2) of it. The measurement is assigned
// automatically only if exactly one person fits and every other person is at
// least AmbiguityGapKg further away from the weight.
func Match(weightKg float64, at time.Time, people []Person, cfg Config) Result {
	cfg = cfg.withDefaults()
	if weightKg <= 0 || math.IsNaN(weightKg) || math.IsInf(weightKg, 0) {
		return Result{Reason: ReasonInvalidWeight}
	}
	var cands []Candidate
	for _, p := range people {
		ref, days, ok := reference(p.History, at, cfg)
		if !ok {
			continue
		}
		tol := p.ToleranceKg + math.Min(days*cfg.DriftPerDayKg, cfg.MaxDriftKg)
		dist := math.Abs(weightKg - ref)
		cands = append(cands, Candidate{PersonID: p.ID, RefKg: ref, DistanceKg: dist, ToleranceKg: tol, DaysSince: days, Within: dist <= tol+epsilon})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].DistanceKg != cands[j].DistanceKg {
			return cands[i].DistanceKg < cands[j].DistanceKg
		}
		return cands[i].PersonID < cands[j].PersonID
	})
	res := Result{Candidates: cands}

	var within []int
	for i, c := range cands {
		if c.Within {
			within = append(within, i)
		}
	}
	switch {
	case len(cands) == 0:
		res.Reason = ReasonNoHistory
	case len(within) == 0:
		res.Reason = ReasonNoCandidate
	case len(within) > 1:
		res.Reason = ReasonAmbiguousMultiple
	default:
		m := cands[within[0]]
		for i, c := range cands {
			if i != within[0] && c.DistanceKg-m.DistanceKg < cfg.AmbiguityGapKg-epsilon {
				res.Reason = ReasonAmbiguousClose
				return res
			}
		}
		id := m.PersonID
		res.PersonID, res.Reason = &id, ReasonMatched
	}
	return res
}

// reference returns the reference weight of a person at a time and the days
// since their latest measurement before it; ok is false without any.
func reference(history []Sample, at time.Time, cfg Config) (ref, daysSince float64, ok bool) {
	var before []Sample
	for _, s := range history {
		if s.At.Before(at) && s.WeightKg > 0 {
			before = append(before, s)
		}
	}
	if len(before) == 0 {
		return 0, 0, false
	}
	sort.SliceStable(before, func(i, j int) bool { return before[i].At.After(before[j].At) }) // newest first
	daysSince = at.Sub(before[0].At).Hours() / 24

	var recent []float64
	for _, s := range before {
		if len(recent) == cfg.RefSamples || at.Sub(s.At).Hours()/24 > cfg.RefWindowDays {
			break
		}
		recent = append(recent, s.WeightKg)
	}
	if len(recent) == 0 {
		return before[0].WeightKg, daysSince, true
	}
	return median(recent), daysSince, true
}

func median(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	if n := len(s); n%2 == 1 {
		return s[n/2]
	} else {
		return (s[n/2-1] + s[n/2]) / 2
	}
}
