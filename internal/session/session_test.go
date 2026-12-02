package session

import (
	"testing"
	"time"

	"github.com/heptau/zygos/internal/device"
)

var t0 = time.Date(2026, 5, 1, 7, 30, 0, 0, time.UTC)

type rec struct {
	tr  *Tracker
	got []Weighing
}

func newRec(cfg Config) *rec {
	r := &rec{}
	r.tr = NewTracker(cfg, func(w Weighing) { r.got = append(r.got, w) })
	return r
}

func at(sec float64) time.Time { return t0.Add(time.Duration(sec * float64(time.Second))) }

func (r *rec) feed(key string, sec float64, kg float64, final bool) {
	r.tr.Feed(key, device.Reading{At: at(sec), WeightKg: kg, Final: final, Protocol: "test"})
}

func (r *rec) weights() []float64 {
	var out []float64
	for _, w := range r.got {
		out = append(out, w.Reading.WeightKg)
	}
	return out
}

func eq(t *testing.T, name string, got, want []float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: got %v, want %v", name, got, want)
		return
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("%s: got %v, want %v", name, got, want)
			return
		}
	}
}

func TestOneWeighingPerStepOn(t *testing.T) {
	r := newRec(Config{})
	// The scale at rest, the weight settling, then the final frame, repeated for a long time.
	r.feed("s", 0, 0, false)
	for i, kg := range []float64{12.0, 48.3, 69.9, 70.4, 70.4, 70.45} {
		r.feed("s", 1+float64(i)*0.2, kg, false)
	}
	if len(r.got) != 0 {
		t.Fatalf("stored before the scale said final: %v", r.weights())
	}
	r.feed("s", 3, 70.45, true)
	eq(t, "at the final frame", r.weights(), []float64{70.45})
	if r.got[0].Key != "s" || !r.got[0].Reading.Final {
		t.Errorf("%+v", r.got[0])
	}
	for s := 3.2; s < 40; s += 0.2 { // the scale keeps repeating its result for 40 seconds
		r.feed("s", s, 70.45, true)
		r.tr.Tick(at(s))
	}
	eq(t, "repetitions", r.weights(), []float64{70.45})
	// The person steps off (zero frames), later someone of the same weight steps on after the cooldown.
	r.feed("s", 41, 0, false)
	r.feed("s", 60, 70.4, false)
	r.feed("s", 60.2, 70.4, true)
	eq(t, "next weighing", r.weights(), []float64{70.45, 70.4})
}

func TestRepetitionsAfterAPauseAreStillIgnoredDuringTheCooldown(t *testing.T) {
	r := newRec(Config{})
	r.feed("s", 0, 70.0, false)
	r.feed("s", 0.2, 70.0, true)
	// Silence for 10 s (longer than Idle, shorter than Cooldown), then the same result is sent again.
	r.tr.Tick(at(10))
	r.feed("s", 10.5, 70.0, true)
	eq(t, "within cooldown", r.weights(), []float64{70.0})
	r.tr.Tick(at(20))
	r.feed("s", 25, 70.0, false)
	r.feed("s", 25.2, 70.0, true)
	eq(t, "after cooldown", r.weights(), []float64{70.0, 70.0})
}

func TestAnotherPersonRightAwayIsANewWeighing(t *testing.T) {
	r := newRec(Config{})
	r.feed("s", 0, 80.0, true)
	r.feed("s", 1, 79.8, true) // the same person wobbling: ignored (within 0.5 kg)
	r.feed("s", 5, 45.0, false)
	r.feed("s", 5.2, 45.0, false)
	r.feed("s", 5.4, 45.1, true) // a child, 5 seconds later
	eq(t, "two people", r.weights(), []float64{80.0, 45.1})
}

func TestScaleWithoutAFinalFlag(t *testing.T) {
	r := newRec(Config{})
	// Steady readings, then silence: stored when the idle time has passed.
	r.feed("s", 0, 61.0, false)
	r.feed("s", 0.3, 61.2, false)
	r.feed("s", 0.6, 61.2, false)
	r.feed("s", 0.9, 61.2, false)
	r.tr.Tick(at(3))
	if len(r.got) != 0 {
		t.Fatal("stored before the idle time")
	}
	r.tr.Tick(at(6.5))
	eq(t, "after silence", r.weights(), []float64{61.2})
	r.tr.Tick(at(30))
	eq(t, "once", r.weights(), []float64{61.2})

	// A fleeting touch (a single reading) is not a weighing.
	r.feed("s", 40, 15.0, false)
	r.tr.Tick(at(50))
	eq(t, "fleeting step", r.weights(), []float64{61.2})
	// A weight that never settled is not stored either.
	for i, kg := range []float64{20, 30, 40, 50, 60} {
		r.feed("s", 60+float64(i)*0.2, kg, false)
	}
	r.tr.Tick(at(80))
	eq(t, "unsettled", r.weights(), []float64{61.2})
}

func TestNoiseAndTinyWeights(t *testing.T) {
	r := newRec(Config{})
	r.feed("s", 0, 1.5, true) // below the minimum: nobody on the scale
	r.feed("s", 1, 0, true)
	r.tr.Tick(at(30))
	if len(r.got) != 0 {
		t.Errorf("stored noise: %v", r.weights())
	}
	// Readings within 0.05 kg count as the same weight.
	r.feed("s", 40, 70.00, false)
	r.feed("s", 40.2, 70.04, false)
	r.tr.Tick(at(50))
	eq(t, "tolerance", r.weights(), []float64{70.04})
}

func TestScalesAreIndependent(t *testing.T) {
	r := newRec(Config{})
	r.feed("bath", 0, 70.0, true)
	r.feed("bed", 1, 70.0, true) // the same weight on another scale a second later is another weighing
	r.feed("bath", 2, 70.0, true)
	if len(r.got) != 2 || r.got[0].Key != "bath" || r.got[1].Key != "bed" {
		t.Errorf("%+v", r.got)
	}
	// The cooldown of one scale does not affect the other.
	r.tr.Tick(at(30))
	r.feed("bed", 31, 70.0, false)
	r.feed("bed", 31.2, 70.0, true)
	if len(r.got) != 3 {
		t.Errorf("%+v", r.got)
	}
}

func TestEmittedReadingIsTheLastOne(t *testing.T) {
	r := newRec(Config{})
	v := 7
	r.tr.Feed("s", device.Reading{At: at(0), WeightKg: 70, Protocol: "p"})
	r.tr.Feed("s", device.Reading{At: at(0.5), WeightKg: 70.02, Final: true, ImpedanceOhm: &v, Protocol: "p", Raw: []byte{1, 2}})
	got := r.got[0].Reading
	if !got.At.Equal(at(0.5)) || got.WeightKg != 70.02 || got.ImpedanceOhm == nil || *got.ImpedanceOhm != 7 || len(got.Raw) != 2 {
		t.Errorf("%+v", got)
	}
}

func TestConfigOverrides(t *testing.T) {
	r := newRec(Config{Cooldown: time.Second, Idle: time.Second, MinWeightKg: 20})
	r.feed("s", 0, 10, true) // below this tracker's minimum
	r.feed("s", 1, 70, false)
	r.feed("s", 1.1, 70, true)
	r.tr.Tick(at(3))
	r.feed("s", 4, 70, false)
	r.feed("s", 4.1, 70, true) // cooldown of one second has passed
	eq(t, "custom config", r.weights(), []float64{70, 70})
}
