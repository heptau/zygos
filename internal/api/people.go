package api

import (
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/heptau/zygos/internal/analysis"
	"github.com/heptau/zygos/internal/metrics"
	"github.com/heptau/zygos/internal/store"
)

// PersonInput creates (ID 0) or updates a person.
type PersonInput struct {
	ID          int64   `json:"id"`
	Slug        string  `json:"slug"`
	Name        string  `json:"name"`
	Sex         string  `json:"sex"`
	BirthDate   string  `json:"birth_date"`
	ToleranceKg float64 `json:"tolerance_kg"`
}

func (a *API) personDTO(p store.Person, st store.PersonStats, heights []store.HeightLog) PersonDTO {
	today := analysis.Day(a.now(), a.loc)
	d := PersonDTO{ID: p.ID, Slug: p.Slug, Name: p.Name, Sex: p.Sex, BirthDate: p.BirthDate,
		ToleranceKg: p.ToleranceKg, Measurements: st.Measurements, LastMeasuredAt: tsPtr(st.LastAt), Heights: st.Heights}
	d.AgeYears = metrics.AgeYears(analysis.Birth(p), today)
	// The newest height record and where it lies on the WHO curve.
	if pts := analysis.HeightPoints(heights); len(pts) > 0 {
		newest := pts[0]
		for _, h := range pts {
			if h.Date.After(newest.Date) {
				newest = h
			}
		}
		day := newest.Date.Format("2006-01-02")
		cm := newest.Cm
		d.RecordCm, d.RecordDate = &cm, &day
		age := metrics.AgeYears(analysis.Birth(p), newest.Date)
		if pc, ok := metrics.HeightPercentile(p.Sex, age, newest.Cm); ok {
			d.RecordPercentile = &pc
		}
		if st, ok := metrics.HeightRangeStatus(p.Sex, age, newest.Cm); ok {
			lo, hi, _ := metrics.ReferenceHeightBand(p.Sex, age)
			d.RecordStatus, d.RecordLowCm, d.RecordHighCm = st, &lo, &hi
		}
	}
	if lo, hi, ok := metrics.ReferenceHeightBand(p.Sex, d.AgeYears); ok {
		d.RangeLowCm, d.RangeHighCm = &lo, &hi
	}
	if est, ok := metrics.HeightAt(analysis.Profile(p), analysis.HeightPoints(heights), today); ok {
		cm := est.Cm
		d.HeightCm, d.HeightSource = &cm, string(est.Source)
	}
	return d
}

// People lists all persons with a summary.
func (a *API) People() ([]PersonDTO, error) {
	persons, err := a.st.ListPersons(ctx())
	if err != nil {
		return nil, fail(err)
	}
	stats, err := a.st.PersonStats(ctx())
	if err != nil {
		return nil, fail(err)
	}
	out := make([]PersonDTO, 0, len(persons))
	for _, p := range persons {
		hs, err := a.st.ListHeights(ctx(), p.ID)
		if err != nil {
			return nil, fail(err)
		}
		out = append(out, a.personDTO(p, stats[p.ID], hs))
	}
	return out, nil
}

func (a *API) person(id int64) (PersonDTO, error) {
	p, err := a.st.GetPerson(ctx(), id)
	if err != nil {
		return PersonDTO{}, fail(err)
	}
	stats, err := a.st.PersonStats(ctx())
	if err != nil {
		return PersonDTO{}, fail(err)
	}
	hs, err := a.st.ListHeights(ctx(), id)
	if err != nil {
		return PersonDTO{}, fail(err)
	}
	return a.personDTO(p, stats[id], hs), nil
}

// SavePerson creates a person (in.ID == 0) or updates one.
func (a *API) SavePerson(in PersonInput) (PersonDTO, error) {
	p := store.Person{ID: in.ID, Slug: in.Slug, Name: strings.TrimSpace(in.Name), Sex: in.Sex, BirthDate: in.BirthDate,
		ToleranceKg: in.ToleranceKg}
	var err error
	if in.ID == 0 {
		var created store.Person
		created, err = a.st.CreatePerson(ctx(), p)
		p.ID = created.ID
	} else {
		if p.ToleranceKg == 0 {
			p.ToleranceKg = store.DefaultToleranceKg
		}
		err = a.st.UpdatePerson(ctx(), p)
	}
	if err != nil {
		return PersonDTO{}, fail(err)
	}
	a.changed("people")
	return a.person(p.ID)
}

// DeletePerson removes a person; their measurements go back to the queue.
func (a *API) DeletePerson(id int64) error {
	if err := a.st.DeletePerson(ctx(), id); err != nil {
		return fail(err)
	}
	a.changed("people", "measurements")
	return nil
}

// SuggestSlug makes a unique identifier from a name ("Zbyněk Vanžura" -> "zbynek-vanzura").
func (a *API) SuggestSlug(name string) (string, error) {
	base := Slugify(name)
	for i := 1; ; i++ {
		slug := base
		if i > 1 {
			slug = fmt.Sprintf("%s-%d", base, i)
		}
		if _, err := a.st.GetPersonBySlug(ctx(), slug); err != nil {
			return slug, nil // not found: free
		}
	}
}

// Slugify turns a name into [a-z0-9-]+ without diacritics.
func Slugify(name string) string {
	var b strings.Builder
	dash := true // no leading dash
	for _, r := range norm.NFD.String(name) {
		switch {
		case unicode.Is(unicode.Mn, r): // a combining accent
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case r >= 'A' && r <= 'Z':
			b.WriteRune(unicode.ToLower(r))
			dash = false
		default:
			if !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	s := strings.TrimRight(b.String(), "-")
	if s == "" {
		return "person"
	}
	return s
}

// Heights lists the height records of a person, newest first.
func (a *API) Heights(personID int64) ([]HeightDTO, error) {
	hs, err := a.st.ListHeights(ctx(), personID)
	if err != nil {
		return nil, fail(err)
	}
	return heightDTOs(hs), nil
}

// SaveHeight records the height of a person on a day (replacing that day's record).
func (a *API) SaveHeight(personID int64, date string, cm float64) error {
	if err := a.st.UpsertHeight(ctx(), personID, date, cm); err != nil {
		return fail(err)
	}
	a.changed("heights")
	return nil
}

// DeleteHeight removes a height record.
func (a *API) DeleteHeight(id int64) error {
	if err := a.st.DeleteHeight(ctx(), id); err != nil {
		return fail(err)
	}
	a.changed("heights")
	return nil
}

// HeightEstimateDTO is a height at a date and whether it is measured.
type HeightEstimateDTO struct {
	Cm     float64 `json:"cm"`
	Source string  `json:"source"`
	OK     bool    `json:"ok"`
}

// HeightOn estimates the height of a person on a date (YYYY-MM-DD).
func (a *API) HeightOn(personID int64, date string) (HeightEstimateDTO, error) {
	p, err := a.st.GetPerson(ctx(), personID)
	if err != nil {
		return HeightEstimateDTO{}, fail(err)
	}
	hs, err := a.st.ListHeights(ctx(), personID)
	if err != nil {
		return HeightEstimateDTO{}, fail(err)
	}
	day, err := parseDay(date)
	if err != nil {
		return HeightEstimateDTO{}, fail(err)
	}
	est, ok := metrics.HeightAt(analysis.Profile(p), analysis.HeightPoints(hs), day)
	return HeightEstimateDTO{Cm: est.Cm, Source: string(est.Source), OK: ok}, nil
}
