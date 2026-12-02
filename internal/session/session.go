// Package session turns the stream of decoded advertisements of a scale into
// finished weighings: one per time a person steps on the scale. A scale
// broadcasts many frames per second while the weight settles and often keeps
// repeating the final one; the tracker stores a weighing once the weight has
// settled and ignores the repetitions. It is a pure state machine: time comes
// from the readings and from Tick, so it needs no clock and is easy to test.
package session

import (
	"math"
	"sync"
	"time"

	"github.com/heptau/zygos/internal/device"
)

// Config tunes the tracker; zero fields take the values of DefaultConfig.
type Config struct {
	// MinWeightKg: lighter readings are a scale at rest, not a weighing.
	MinWeightKg float64
	// Idle: without a frame with weight for this long, a weighing is over.
	Idle time.Duration
	// MinStable: how many consecutive equal readings make a weight settled
	// when the scale does not flag its final frame.
	MinStable int
	// Cooldown: repeated frames of the weight just stored are ignored for
	// this long (and for as long as the scale keeps sending them).
	Cooldown time.Duration
	// NewWeighingKg: a weight this much different from the one just stored is a
	// new weighing at once (another person), cooldown or not.
	NewWeighingKg float64
	// StableKg: readings within this distance count as the same weight.
	StableKg float64
}

// DefaultConfig returns the default tuning.
func DefaultConfig() Config {
	return Config{MinWeightKg: 2, Idle: 5 * time.Second, MinStable: 2, Cooldown: 15 * time.Second, NewWeighingKg: 0.5, StableKg: 0.05}
}

// Effective returns the config with the defaults filled in.
func (c Config) Effective() Config { return c.withDefaults() }

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.MinWeightKg == 0 {
		c.MinWeightKg = d.MinWeightKg
	}
	if c.Idle == 0 {
		c.Idle = d.Idle
	}
	if c.MinStable == 0 {
		c.MinStable = d.MinStable
	}
	if c.Cooldown == 0 {
		c.Cooldown = d.Cooldown
	}
	if c.NewWeighingKg == 0 {
		c.NewWeighingKg = d.NewWeighingKg
	}
	if c.StableKg == 0 {
		c.StableKg = d.StableKg
	}
	return c
}

// Weighing is a finished weighing of one scale.
type Weighing struct {
	Key     string // the scale (driver and address)
	Reading device.Reading
}

type phase int

const (
	idle     phase = iota
	tracking       // a person is on the scale, the weight is settling
	done           // the weighing was reported, repeated frames are ignored
)

type scale struct {
	phase  phase
	weight float64        // the weight being tracked
	stable int            // consecutive readings of that weight
	last   device.Reading // the latest reading with weight
	lastAt time.Time      // when it arrived

	emittedAt time.Time
	emittedKg float64
	hasEmit   bool
}

// Tracker follows many scales. It is safe for concurrent use.
type Tracker struct {
	cfg  Config
	emit func(Weighing)

	mu     sync.Mutex
	scales map[string]*scale
}

// NewTracker creates a tracker; emit is called (without the tracker's lock
// held) for every finished weighing.
func NewTracker(cfg Config, emit func(Weighing)) *Tracker {
	return &Tracker{cfg: cfg.withDefaults(), emit: emit, scales: map[string]*scale{}}
}

func (t *Tracker) get(key string) *scale {
	s := t.scales[key]
	if s == nil {
		s = &scale{}
		t.scales[key] = s
	}
	return s
}

// Feed gives the tracker a reading of the scale with the given key.
func (t *Tracker) Feed(key string, r device.Reading) {
	t.mu.Lock()
	w := t.feed(key, r)
	t.mu.Unlock()
	if w != nil {
		t.emit(*w)
	}
}

// Tick lets the tracker notice silence: it finishes weighings whose scale has
// stopped sending and forgets finished ones. Call it about once a second.
func (t *Tracker) Tick(now time.Time) {
	t.mu.Lock()
	var out []Weighing
	for key, s := range t.scales {
		if now.Sub(s.lastAt) < t.cfg.Idle {
			continue
		}
		switch s.phase {
		case tracking:
			// The person stepped off before the scale called the weight final:
			// it counts if the weight was steady for a few readings.
			if s.stable >= t.cfg.MinStable {
				out = append(out, t.finish(key, s))
			} else {
				s.phase = idle
			}
		case done:
			s.phase = idle
		}
	}
	t.mu.Unlock()
	for _, w := range out {
		t.emit(w)
	}
}

func (t *Tracker) feed(key string, r device.Reading) *Weighing {
	s := t.get(key)
	kg := r.WeightKg
	if kg < t.cfg.MinWeightKg {
		// A scale at rest: nobody is on it. A finished weighing is over.
		if s.phase == done {
			s.phase = idle
		}
		return nil
	}
	if s.phase == done {
		if math.Abs(kg-s.emittedKg) <= t.cfg.NewWeighingKg {
			s.lastAt = r.At // still the same weighing, the scale repeats its result
			return nil
		}
		s.phase = idle // another person
	}
	if s.phase == idle {
		// Late frames of the weighing just stored, after a pause: still ignored during the cooldown.
		if s.hasEmit && math.Abs(kg-s.emittedKg) <= t.cfg.NewWeighingKg && r.At.Sub(s.emittedAt) < t.cfg.Cooldown {
			s.lastAt = r.At
			return nil
		}
		s.phase, s.weight, s.stable = tracking, kg, 0
	}
	if math.Abs(kg-s.weight) <= t.cfg.StableKg {
		s.stable++
	} else {
		s.weight, s.stable = kg, 1
	}
	s.last, s.lastAt = r, r.At
	if r.Final {
		w := t.finish(key, s)
		return &w
	}
	return nil
}

// finish reports the tracked weighing and starts ignoring its repetitions.
func (t *Tracker) finish(key string, s *scale) Weighing {
	s.phase = done
	s.emittedAt, s.emittedKg, s.hasEmit = s.last.At, s.last.WeightKg, true
	s.lastAt = s.last.At
	return Weighing{Key: key, Reading: s.last}
}
