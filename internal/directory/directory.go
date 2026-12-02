// Package directory summarises who is stored in Zygos and what data they
// have. It is the shared answer of `zygos persons` and the MCP tool
// list_persons, so both agree.
package directory

import (
	"context"
	"time"

	"github.com/heptau/zygos/internal/store"
)

// Person is one person with a summary of their data.
type Person struct {
	Slug             string  `json:"slug"`
	Name             string  `json:"name"`
	Sex              string  `json:"sex"`
	BirthDate        string  `json:"birth_date"`
	ToleranceKg      float64 `json:"tolerance_kg"`
	Measurements     int     `json:"measurements"`
	Heights          int     `json:"heights"`
	FirstMeasurement *string `json:"first_measurement"`
	LastMeasurement  *string `json:"last_measurement"`
}

// Report lists the persons and how many measurements wait for an owner.
type Report struct {
	Persons                []Person `json:"persons"`
	UnassignedMeasurements int      `json:"unassigned_measurements"`
}

// Load reads the report from the database.
func Load(ctx context.Context, st *store.Store) (Report, error) {
	persons, err := st.ListPersons(ctx)
	if err != nil {
		return Report{}, err
	}
	stats, err := st.PersonStats(ctx)
	if err != nil {
		return Report{}, err
	}
	counts, err := st.CountByStatus(ctx)
	if err != nil {
		return Report{}, err
	}
	rep := Report{Persons: []Person{}, UnassignedMeasurements: counts[store.StatusUnassigned]}
	for _, p := range persons {
		s := stats[p.ID]
		o := Person{Slug: p.Slug, Name: p.Name, Sex: p.Sex, BirthDate: p.BirthDate,
			ToleranceKg: p.ToleranceKg, Measurements: s.Measurements, Heights: s.Heights}
		if s.FirstAt != nil {
			f := s.FirstAt.Format(time.RFC3339)
			o.FirstMeasurement = &f
		}
		if s.LastAt != nil {
			l := s.LastAt.Format(time.RFC3339)
			o.LastMeasurement = &l
		}
		rep.Persons = append(rep.Persons, o)
	}
	return rep, nil
}
