package matcher

import (
	"math"
	"testing"
	"time"
)

var t0 = time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)

func ago(days float64) time.Time { return t0.Add(-time.Duration(days * 24 * float64(time.Hour))) }

// person with measurements (kg) taken the given number of days before t0, newest first.
func person(id int64, tol float64, samples ...[2]float64) Person {
	p := Person{ID: id, ToleranceKg: tol}
	for _, s := range samples {
		p.History = append(p.History, Sample{At: ago(s[0]), WeightKg: s[1]})
	}
	return p
}

func matchedID(r Result) int64 {
	if r.PersonID == nil {
		return 0
	}
	return *r.PersonID
}

func TestMatchDecisions(t *testing.T) {
	jan := person(1, 2.5, [2]float64{1, 80})
	eva := person(2, 2.5, [2]float64{1, 60})
	cases := []struct {
		name   string
		w      float64
		people []Person
		want   int64 // 0 = not assigned
		reason Reason
	}{
		{"one person, within tolerance", 81.5, []Person{jan}, 1, ReasonMatched},
		{"one person, exactly at the tolerance", 82.5, []Person{jan}, 1, ReasonMatched},
		{"one person, just outside: a visitor", 82.6, []Person{jan}, 0, ReasonNoCandidate},
		{"two clearly different people", 80.5, []Person{jan, eva}, 1, ReasonMatched},
		{"the other one of the two", 59, []Person{jan, eva}, 2, ReasonMatched},
		{"nobody is near", 70, []Person{jan, eva}, 0, ReasonNoCandidate},
		{"two people within tolerance", 70, []Person{person(1, 2.5, [2]float64{1, 71}), person(2, 2.5, [2]float64{1, 69})}, 0, ReasonAmbiguousMultiple},
		{"nobody has history", 70, []Person{{ID: 1, ToleranceKg: 2.5}, {ID: 2, ToleranceKg: 2.5}}, 0, ReasonNoHistory},
		{"no people at all", 70, nil, 0, ReasonNoHistory},
		{"zero weight", 0, []Person{jan}, 0, ReasonInvalidWeight},
		{"negative weight", -5, []Person{jan}, 0, ReasonInvalidWeight},
		{"NaN weight", math.NaN(), []Person{jan}, 0, ReasonInvalidWeight},
	}
	for _, c := range cases {
		r := Match(c.w, t0, c.people, Config{})
		if matchedID(r) != c.want || r.Reason != c.reason {
			t.Errorf("%s: got person %d reason %q, want person %d reason %q", c.name, matchedID(r), r.Reason, c.want, c.reason)
		}
	}
}

func TestMatchAmbiguityGap(t *testing.T) {
	// Only Anna fits (distance 1.9), but Bob, outside his tight tolerance, is only 0.2 kg further: too close to call.
	anna := person(1, 2.5, [2]float64{1, 80})
	bob := person(2, 1.0, [2]float64{1, 84})
	r := Match(81.9, t0, []Person{anna, bob}, Config{})
	if r.PersonID != nil || r.Reason != ReasonAmbiguousClose {
		t.Fatalf("got %+v", r)
	}
	if len(r.Candidates) != 2 || r.Candidates[0].PersonID != 1 || !r.Candidates[0].Within || r.Candidates[1].Within {
		t.Errorf("candidates: %+v", r.Candidates)
	}
	// Bob 1.5 kg further than Anna is enough.
	bob = person(2, 1.0, [2]float64{1, 85.4}) // distance 3.5; 3.5-1.9 = 1.6
	if r := Match(81.9, t0, []Person{anna, bob}, Config{}); matchedID(r) != 1 {
		t.Errorf("gap 1.6: %+v", r)
	}
	// Exactly the gap counts as enough.
	bob = person(2, 1.0, [2]float64{1, 85.3}) // distance 3.4; 3.4-1.9 = 1.5
	if r := Match(81.9, t0, []Person{anna, bob}, Config{}); matchedID(r) != 1 {
		t.Errorf("gap 1.5: %+v", r)
	}
	// The gap is configurable.
	bob = person(2, 1.0, [2]float64{1, 85.4})
	if r := Match(81.9, t0, []Person{anna, bob}, Config{AmbiguityGapKg: 2}); r.Reason != ReasonAmbiguousClose {
		t.Errorf("gap 2.0: %+v", r)
	}
	// The one that fits need not be the nearest: if another person is nearer, that is ambiguous too.
	wide := person(1, 5, [2]float64{1, 85})   // distance 3, within its wide tolerance
	near := person(2, 0.5, [2]float64{1, 79}) // distance 2, outside its tolerance but nearer
	if r := Match(82, t0, []Person{wide, near}, Config{}); r.Reason != ReasonAmbiguousClose || r.PersonID != nil {
		t.Errorf("nearer non-fitting person: %+v", r)
	}
}

func TestMatchToleranceGrowsWithTime(t *testing.T) {
	// Tolerance 2.5 + 0.05 kg/day, at most +2.0 kg.
	cases := []struct {
		name string
		days float64
		w    float64
		want int64
	}{
		{"fresh: 2.5 allowed", 1, 82.5, 1},    // tol 2.55
		{"fresh: 2.6 refused", 1, 82.6, 0},    // tol 2.55
		{"20 days: 3.5 allowed", 20, 83.4, 1}, // tol 3.5
		{"20 days: 3.6 refused", 20, 83.6, 0},
		{"40 days: capped drift, 4.5 allowed", 40, 84.4, 1}, // tol 4.5 (2.0 cap reached at 40 days)
		{"400 days: still only 4.5", 400, 84.6, 0},
	}
	for _, c := range cases {
		r := Match(c.w, t0, []Person{person(1, 2.5, [2]float64{c.days, 80})}, Config{})
		if matchedID(r) != c.want {
			t.Errorf("%s: got %+v", c.name, r)
		}
	}
	r := Match(81, t0, []Person{person(1, 2.5, [2]float64{20, 80})}, Config{})
	c := r.Candidates[0]
	if math.Abs(c.ToleranceKg-3.5) > 1e-9 || math.Abs(c.DaysSince-20) > 1e-9 || math.Abs(c.DistanceKg-1) > 1e-9 || c.RefKg != 80 {
		t.Errorf("candidate details: %+v", c)
	}
}

func TestMatchReferenceWeight(t *testing.T) {
	// The latest of three is an outlier (wearing shoes); the median of the three is the reference.
	p := person(1, 2.5, [2]float64{1, 84}, [2]float64{3, 80}, [2]float64{5, 80.2}) // median 80.2
	if r := Match(80.5, t0, []Person{p}, Config{}); matchedID(r) != 1 || r.Candidates[0].RefKg != 80.2 {
		t.Errorf("median reference: %+v", r)
	}
	// Only the latest three count: older, very different samples do not matter.
	p = person(1, 2.5, [2]float64{1, 80}, [2]float64{2, 80.4}, [2]float64{3, 79.8}, [2]float64{4, 95}, [2]float64{5, 95})
	if r := Match(80.3, t0, []Person{p}, Config{}); r.Candidates[0].RefKg != 80 {
		t.Errorf("only three newest: %+v", r.Candidates[0])
	}
	// Two samples: their mean.
	p = person(1, 2.5, [2]float64{1, 80}, [2]float64{2, 81})
	if r := Match(80.5, t0, []Person{p}, Config{}); r.Candidates[0].RefKg != 80.5 {
		t.Errorf("two samples: %+v", r.Candidates[0])
	}
	// Samples older than 30 days drop out while newer ones exist ...
	p = person(1, 2.5, [2]float64{5, 80}, [2]float64{40, 70})
	if r := Match(80, t0, []Person{p}, Config{}); r.Candidates[0].RefKg != 80 {
		t.Errorf("window: %+v", r.Candidates[0])
	}
	// ... and if all are older, the last one is the reference.
	p = person(1, 2.5, [2]float64{45, 80}, [2]float64{60, 70}, [2]float64{70, 70})
	if r := Match(80, t0, []Person{p}, Config{}); r.Candidates[0].RefKg != 80 || r.Candidates[0].DaysSince != 45 {
		t.Errorf("only old samples: %+v", r.Candidates[0])
	}
}

func TestMatchIgnoresTheFutureAndBadSamples(t *testing.T) {
	// A measurement is judged by what was known at its time: later samples are history that did not exist yet.
	p := Person{ID: 1, ToleranceKg: 2.5, History: []Sample{{At: ago(-3), WeightKg: 80}, {At: t0, WeightKg: 80}, {At: ago(2), WeightKg: 0}}}
	if r := Match(80, t0, []Person{p}, Config{}); r.Reason != ReasonNoHistory {
		t.Errorf("got %+v", r)
	}
	p.History = append(p.History, Sample{At: ago(2), WeightKg: 75})
	if r := Match(75.5, t0, []Person{p}, Config{}); matchedID(r) != 1 || r.Candidates[0].RefKg != 75 {
		t.Errorf("got %+v", r)
	}
}

func TestMatchCandidatesRanked(t *testing.T) {
	a := person(3, 2.5, [2]float64{1, 70})
	b := person(1, 2.5, [2]float64{1, 90})
	c := person(2, 2.5, [2]float64{1, 78})
	nohist := Person{ID: 9, ToleranceKg: 2.5}
	r := Match(77, t0, []Person{a, b, c, nohist}, Config{})
	var ids []int64
	for _, cand := range r.Candidates {
		ids = append(ids, cand.PersonID)
	}
	if len(ids) != 3 || ids[0] != 2 || ids[1] != 3 || ids[2] != 1 {
		t.Errorf("ranking by distance: %v", ids)
	}
	if r.Reason != ReasonMatched || matchedID(r) != 2 {
		t.Errorf("got %+v", r)
	}
	// Equal distance: lower id first, and it is ambiguous when both fit.
	r = Match(75, t0, []Person{person(5, 2.5, [2]float64{1, 74}), person(4, 2.5, [2]float64{1, 76})}, Config{})
	if r.Candidates[0].PersonID != 4 || r.Reason != ReasonAmbiguousMultiple {
		t.Errorf("tie: %+v", r)
	}
}
