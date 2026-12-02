package api

import (
	"fmt"
	"strings"
	"time"

	"github.com/heptau/zygos/internal/analysis"
	"github.com/heptau/zygos/internal/matcher"
	"github.com/heptau/zygos/internal/store"
)

// MeasurementInput is a hand-typed (or test) measurement.
type MeasurementInput struct {
	PersonID     *int64   `json:"person_id"`   // nil: let the matcher decide
	ScaleID      *int64   `json:"scale_id"`    // nil: no scale, so no calibration
	MeasuredAt   string   `json:"measured_at"` // "2026-05-01T07:30" (local) or RFC 3339; empty = now
	WeightKg     float64  `json:"weight_kg"`   // raw weight as the scale shows it
	ImpedanceOhm *int     `json:"impedance_ohm"`
	HeartRate    *int     `json:"heart_rate_bpm"`
	Note         string   `json:"note"`
	Tags         []string `json:"tags"`
}

// AddResult says what happened to an added measurement.
type AddResult struct {
	ID       int64  `json:"id"`
	Status   string `json:"status"`
	PersonID *int64 `json:"person_id"`
	Reason   string `json:"reason"` // matcher reason when it was asked
}

var inputLayouts = []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04"}

func (a *API) parseInputTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return a.now(), nil
	}
	for _, l := range inputLayouts {
		if t, err := time.ParseInLocation(l, s, a.loc); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, userError("invalid", fmt.Sprintf("date and time %q is not valid", s))
}

func parseDay(s string) (time.Time, error) {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}, userError("invalid", fmt.Sprintf("date %q must be YYYY-MM-DD", s))
	}
	return t, nil
}

// AddMeasurement stores a hand-typed measurement. With a person it is
// assigned to them (manual); without, the matcher decides, as for a reading
// of the scale.
func (a *API) AddMeasurement(in MeasurementInput) (AddResult, error) {
	at, err := a.parseInputTime(in.MeasuredAt)
	if err != nil {
		return AddResult{}, err
	}
	m := store.Measurement{MeasuredAt: at, Source: store.SourceManual, DeviceID: in.ScaleID, WeightKg: in.WeightKg,
		ImpedanceOhm: in.ImpedanceOhm, HeartRateBPM: in.HeartRate, Note: in.Note, Tags: in.Tags, ReceivedAt: a.now()}
	if in.PersonID != nil {
		m.PersonID, m.Status = in.PersonID, store.StatusManual
	}
	saved, err := a.st.InsertMeasurement(ctx(), m)
	if err != nil {
		return AddResult{}, fail(err)
	}
	res := AddResult{ID: saved.ID, Status: saved.Status, PersonID: saved.PersonID}
	if in.PersonID == nil {
		r, err := matcher.Assign(ctx(), a.st, saved.ID, a.matcherConfig())
		if err != nil {
			return res, fail(err)
		}
		res.Reason = string(r.Reason)
		if r.PersonID != nil {
			res.Status, res.PersonID = store.StatusAuto, r.PersonID
		}
	}
	a.changed("measurements")
	return res, nil
}

// MeasurementTags is the fixed list of tags a measurement can carry.
func (a *API) MeasurementTags() []string { return append([]string(nil), store.Tags...) }

// SetMeasurementContext replaces the tags and the note of a measurement.
func (a *API) SetMeasurementContext(id int64, tags []string, note string) error {
	if err := a.st.SetMeasurementContext(ctx(), id, tags, note); err != nil {
		return fail(err)
	}
	a.changed("measurements")
	return nil
}

// SetAssignment changes whose a measurement is: status manual with a person,
// unassigned or ignored without one.
func (a *API) SetAssignment(id int64, personID *int64, status string) error {
	if err := a.st.SetAssignment(ctx(), id, personID, status); err != nil {
		return fail(err)
	}
	a.changed("measurements")
	return nil
}

// DeleteMeasurement permanently deletes a measurement.
func (a *API) DeleteMeasurement(id int64) error {
	if err := a.st.DeleteMeasurement(ctx(), id); err != nil {
		return fail(err)
	}
	a.changed("measurements")
	return nil
}

// CandidateDTO is a person who might own a measurement.
type CandidateDTO struct {
	PersonID int64   `json:"person_id"`
	Name     string  `json:"name"`
	DiffKg   float64 `json:"diff_kg"` // distance from their usual weight
	Within   bool    `json:"within"`  // within their tolerance
}

// QueueRowDTO is an unassigned measurement with the matcher's opinion.
type QueueRowDTO struct {
	Measurement MeasurementDTO `json:"measurement"`
	Reason      string         `json:"reason"`
	Candidates  []CandidateDTO `json:"candidates"` // nearest first
}

// Unassigned lists the measurements waiting for an owner, newest first, with
// a hint who it may be.
func (a *API) Unassigned() ([]QueueRowDTO, error) {
	ms, err := a.st.ListMeasurements(ctx(), store.MeasurementFilter{Statuses: []string{store.StatusUnassigned}})
	if err != nil {
		return nil, fail(err)
	}
	devices, err := a.deviceMap()
	if err != nil {
		return nil, fail(err)
	}
	persons, err := a.st.ListPersons(ctx())
	if err != nil {
		return nil, fail(err)
	}
	names := map[int64]string{}
	for _, p := range persons {
		names[p.ID] = p.Name
	}
	cfg := a.matcherConfig()
	out := make([]QueueRowDTO, 0, len(ms))
	for _, m := range ms {
		row := analysis.Row{M: m, Scale: analysis.ScaleName(m, devices), Local: m.MeasuredAt.In(a.loc),
			Weight: analysis.Calibration(m, devices).Apply(m.WeightKg)}
		res, err := matcher.Evaluate(ctx(), a.st, m, cfg)
		if err != nil {
			return nil, fail(err)
		}
		q := QueueRowDTO{Measurement: measurementDTO(row), Reason: string(res.Reason), Candidates: []CandidateDTO{}}
		for _, c := range res.Candidates {
			q.Candidates = append(q.Candidates, CandidateDTO{PersonID: c.PersonID, Name: names[c.PersonID], DiffKg: c.DistanceKg, Within: c.Within})
		}
		out = append(out, q)
	}
	return out, nil
}

// RematchUnassigned runs the matcher over the queue and returns how many
// measurements were assigned.
func (a *API) RematchUnassigned() (int, error) {
	n, err := matcher.RematchUnassigned(ctx(), a.st, a.matcherConfig())
	if err != nil {
		return 0, fail(err)
	}
	if n > 0 {
		a.changed("measurements")
	}
	return n, nil
}

// QueueSize is the number of unassigned measurements (for the menu badge).
func (a *API) QueueSize() (int, error) {
	counts, err := a.st.CountByStatus(ctx())
	if err != nil {
		return 0, fail(err)
	}
	return counts[store.StatusUnassigned], nil
}
