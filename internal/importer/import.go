package importer

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/heptau/zygos/internal/store"
)

// Options of one import.
type Options struct {
	// DryRun reports what would happen and writes nothing.
	DryRun bool
	// Location is how a time without a zone is read; nil means the local zone.
	Location *time.Location
	// Origin says where the data come from (OriginOKOK, OriginCSV, OriginJSON, OriginMCP);
	// it is stored with every imported measurement and reported in the Result. Empty = unknown.
	Origin string
}

// Origins of imported data.
const (
	OriginOKOK = "okok_app" // the .xlsx history export of the OKOK app
	OriginCSV  = "csv"
	OriginJSON = "json"
	OriginMCP  = "mcp" // sent by an AI agent through the MCP server
)

// Item statuses.
const (
	StatusCreated   = "created"
	StatusExisting  = "existing"  // a person that was already there
	StatusDuplicate = "duplicate" // already stored, skipped
	StatusError     = "error"     // rejected, see Message
)

// Item is the outcome for one entry of the payload.
type Item struct {
	Kind    string `json:"kind"`  // "person", "height" or "measurement"
	Index   int    `json:"index"` // position in its array of the payload, from 0
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

// Result summarises an import. Entries with errors are rejected, everything
// else is imported (or, in a dry run, would be).
type Result struct {
	DryRun bool `json:"dry_run"`
	// Origin: where the data came from (see Options.Origin).
	Origin string `json:"origin,omitempty"`

	PersonsCreated  int `json:"persons_created"`
	PersonsExisting int `json:"persons_existing"`

	HeightsCreated   int `json:"heights_created"`
	HeightsDuplicate int `json:"heights_duplicate"`

	MeasurementsCreated    int `json:"measurements_created"`
	MeasurementsUnassigned int `json:"measurements_unassigned"` // of those created: waiting in the queue
	MeasurementsDuplicate  int `json:"measurements_duplicate"`

	Errors int `json:"errors"`

	// Items lists every entry that was not simply created: duplicates,
	// existing persons and errors, with the reason.
	Items []Item `json:"items,omitempty"`
}

var errDryRun = errors.New("dry run")

// Two measurements are the same weighing if they are this close in time and weight.
const (
	duplicateWindow   = time.Minute
	duplicateWeightKg = 0.05
)

// Import adds the payload to the database in one transaction. Rejected
// entries are reported and skipped; a database failure undoes everything.
func Import(ctx context.Context, st *store.Store, p *Payload, opt Options) (*Result, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	loc := opt.Location
	if loc == nil {
		loc = time.Local
	}
	res := &Result{DryRun: opt.DryRun, Origin: opt.Origin}
	err := st.InTx(ctx, func(tx *store.Store) error {
		im := &run{ctx: ctx, tx: tx, loc: loc, res: res, origin: opt.Origin, people: map[string]*store.Person{}, heights: map[int64][]store.HeightLog{}}
		if err := im.persons(p.Persons); err != nil {
			return err
		}
		if err := im.heightLogs(p.Heights); err != nil {
			return err
		}
		if err := im.measurements(p.Measurements); err != nil {
			return err
		}
		if opt.DryRun {
			return errDryRun
		}
		return nil
	})
	if err != nil && !errors.Is(err, errDryRun) {
		return nil, err
	}
	return res, nil
}

type run struct {
	ctx    context.Context
	tx     *store.Store
	loc    *time.Location
	res    *Result
	origin string

	people  map[string]*store.Person // slug -> person; nil value = known not to exist
	heights map[int64][]store.HeightLog
}

func (im *run) note(kind string, i int, status, format string, a ...any) {
	if status == StatusError {
		im.res.Errors++
	}
	im.res.Items = append(im.res.Items, Item{Kind: kind, Index: i, Status: status, Message: fmt.Sprintf(format, a...)})
}

// person looks a slug up (once); nil when there is no such person.
func (im *run) person(slug string) (*store.Person, error) {
	if p, ok := im.people[slug]; ok {
		return p, nil
	}
	p, err := im.tx.GetPersonBySlug(im.ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		im.people[slug] = nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	im.people[slug] = &p
	return &p, nil
}

func (im *run) unknownPerson(slug string) string {
	persons, _ := im.tx.ListPersons(im.ctx)
	known := make([]string, 0, len(persons))
	for _, p := range persons {
		known = append(known, p.Slug)
	}
	sort.Strings(known)
	if len(known) == 0 {
		return fmt.Sprintf("unknown person %q (there are no persons yet: add it under \"persons\")", slug)
	}
	return fmt.Sprintf("unknown person %q (known: %s)", slug, strings.Join(known, ", "))
}

func (im *run) persons(in []PersonIn) error {
	for i, pi := range in {
		existing, err := im.person(pi.Slug)
		if err != nil {
			return err
		}
		if existing != nil {
			im.res.PersonsExisting++
			im.note("person", i, StatusExisting, "person %q exists already and is left unchanged", pi.Slug)
			continue
		}
		sp := store.Person{Slug: pi.Slug, Name: pi.Name, Sex: pi.Sex, BirthDate: pi.BirthDate}
		if pi.ToleranceKg != nil {
			sp.ToleranceKg = *pi.ToleranceKg
		}
		created, err := im.tx.CreatePerson(im.ctx, sp)
		switch {
		case errors.Is(err, store.ErrInvalid), errors.Is(err, store.ErrDuplicate):
			im.note("person", i, StatusError, "%s", reason(err))
		case err != nil:
			return err
		default:
			im.people[pi.Slug] = &created
			im.res.PersonsCreated++
		}
	}
	return nil
}

func (im *run) heightLogs(in []HeightIn) error {
	for i, hi := range in {
		if hi.HeightCm == nil {
			im.note("height", i, StatusError, "height_cm is required")
			continue
		}
		p, err := im.person(hi.Person)
		if err != nil {
			return err
		}
		if p == nil {
			im.note("height", i, StatusError, "%s", im.unknownPerson(hi.Person))
			continue
		}
		if _, err := time.Parse("2006-01-02", hi.Date); err != nil {
			im.note("height", i, StatusError, "date %q must be YYYY-MM-DD", hi.Date)
			continue
		}
		if _, loaded := im.heights[p.ID]; !loaded {
			logs, err := im.tx.ListHeights(im.ctx, p.ID)
			if err != nil {
				return err
			}
			im.heights[p.ID] = logs // the key exists even for an empty history
		}
		same := false
		conflict := false
		for _, h := range im.heights[p.ID] {
			if h.MeasuredAt == hi.Date {
				if math.Abs(h.HeightCm-*hi.HeightCm) < 0.05 {
					same = true
				} else {
					conflict = true
					im.note("height", i, StatusError, "a height of %.1f cm is already recorded for %s; an import never overwrites", h.HeightCm, hi.Date)
				}
			}
		}
		switch {
		case conflict:
		case same:
			im.res.HeightsDuplicate++
			im.note("height", i, StatusDuplicate, "already recorded")
		default:
			if err := im.tx.UpsertHeight(im.ctx, p.ID, hi.Date, *hi.HeightCm); err != nil {
				if errors.Is(err, store.ErrInvalid) {
					im.note("height", i, StatusError, "%s", reason(err))
					continue
				}
				return err
			}
			im.heights[p.ID] = append(im.heights[p.ID], store.HeightLog{PersonID: p.ID, MeasuredAt: hi.Date, HeightCm: *hi.HeightCm})
			im.res.HeightsCreated++
		}
	}
	return nil
}

func (im *run) measurements(in []MeasurementIn) error {
	for i, mi := range in {
		at, err := parseTime(mi.MeasuredAt, im.loc)
		if err != nil {
			im.note("measurement", i, StatusError, "%s", err)
			continue
		}
		if mi.WeightKg == nil {
			im.note("measurement", i, StatusError, "weight_kg is required")
			continue
		}
		tags, err := store.NormalizeTags(mi.Tags)
		if err != nil {
			im.note("measurement", i, StatusError, "%s", reason(err))
			continue
		}
		m := store.Measurement{
			Tags: tags, MeasuredAt: at, Source: store.SourceImport, WeightKg: *mi.WeightKg,
			ImpedanceOhm: mi.ImpedanceOhm, ImpedanceHighOhm: mi.ImpedanceHighOhm, HeartRateBPM: mi.HeartRateBPM,
			Note: mi.Note, ImportRef: mi.Ref, Status: store.StatusUnassigned, Driver: im.origin,
		}
		if mi.Person != "" {
			p, err := im.person(mi.Person)
			if err != nil {
				return err
			}
			if p == nil {
				im.note("measurement", i, StatusError, "%s", im.unknownPerson(mi.Person))
				continue
			}
			m.PersonID, m.Status = &p.ID, store.StatusManual
		}
		dup, err := im.nearDuplicate(m)
		if err != nil {
			return err
		}
		if dup {
			im.res.MeasurementsDuplicate++
			im.note("measurement", i, StatusDuplicate, "a measurement of %.2f kg at about this time is already stored", m.WeightKg)
			continue
		}
		_, err = im.tx.InsertMeasurement(im.ctx, m)
		switch {
		case errors.Is(err, store.ErrDuplicate):
			im.res.MeasurementsDuplicate++
			im.note("measurement", i, StatusDuplicate, "ref %q was imported already", mi.Ref)
		case errors.Is(err, store.ErrInvalid):
			im.note("measurement", i, StatusError, "%s", reason(err))
		case err != nil:
			return err
		default:
			im.res.MeasurementsCreated++
			if m.PersonID == nil {
				im.res.MeasurementsUnassigned++
			}
		}
	}
	return nil
}

// nearDuplicate finds a stored measurement of about the same weight at about
// the same time that is not clearly somebody else's: it has no owner yet, or
// the same one, or the imported one names no owner.
func (im *run) nearDuplicate(m store.Measurement) (bool, error) {
	from, to := m.MeasuredAt.Add(-duplicateWindow), m.MeasuredAt.Add(duplicateWindow+time.Millisecond)
	near, err := im.tx.ListMeasurements(im.ctx, store.MeasurementFilter{From: &from, To: &to})
	if err != nil {
		return false, err
	}
	for _, c := range near {
		if math.Abs(c.WeightKg-m.WeightKg) > duplicateWeightKg+1e-9 {
			continue
		}
		if m.PersonID == nil || c.PersonID == nil || *c.PersonID == *m.PersonID {
			return true, nil
		}
	}
	return false, nil
}

var timeLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04",
}

// parseTime reads a timestamp; one without a zone is taken in loc.
func parseTime(s string, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errors.New("measured_at is required")
	}
	for _, layout := range timeLayouts {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("measured_at %q must be RFC 3339 like 2026-05-01T07:30:00+02:00 (a time without zone is read as local time)", s)
}

// reason strips the package prefix from a store error for the report.
func reason(err error) string {
	msg := err.Error()
	for _, prefix := range []string{"store: invalid value: ", "store: duplicate: "} {
		msg = strings.TrimPrefix(msg, prefix)
	}
	return msg
}
