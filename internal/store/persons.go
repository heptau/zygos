package store

import (
	"context"
	"database/sql"
	"regexp"
	"time"
)

// Person is a household member whose measurements are tracked.
type Person struct {
	ID          int64
	Slug        string // [a-z0-9-]+, file/URL identifier
	Name        string
	Sex         string // "M" or "F"
	BirthDate   string // YYYY-MM-DD
	ToleranceKg float64
	DataRev     int64 // changes whenever anything exported for this person changes
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// DefaultToleranceKg is the matcher tolerance of a new person.
const DefaultToleranceKg = 2.5

var slugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func (p *Person) validate() error {
	switch {
	case !slugRE.MatchString(p.Slug):
		return invalid("slug %q must match [a-z0-9][a-z0-9-]*", p.Slug)
	case p.Name == "":
		return invalid("name is empty")
	case p.Sex != "M" && p.Sex != "F":
		return invalid("sex %q must be M or F", p.Sex)
	case p.ToleranceKg <= 0:
		return invalid("tolerance must be positive")
	}
	if _, err := time.Parse(dateLayout, p.BirthDate); err != nil {
		return invalid("birth date %q must be YYYY-MM-DD", p.BirthDate)
	}
	return nil
}

const dateLayout = "2006-01-02"

const personColumns = `id, slug, name, sex, birth_date, tolerance_kg, data_rev, created_at, updated_at`

func scanPerson(sc interface{ Scan(...any) error }) (Person, error) {
	var p Person
	var created, updated string
	if err := sc.Scan(&p.ID, &p.Slug, &p.Name, &p.Sex, &p.BirthDate, &p.ToleranceKg, &p.DataRev, &created, &updated); err != nil {
		return Person{}, err
	}
	var err error
	if p.CreatedAt, err = parseTime(created); err != nil {
		return Person{}, err
	}
	if p.UpdatedAt, err = parseTime(updated); err != nil {
		return Person{}, err
	}
	return p, nil
}

// CreatePerson inserts p (ID, DataRev and timestamps are assigned) and
// returns the stored person. A zero ToleranceKg becomes DefaultToleranceKg.
func (s *Store) CreatePerson(ctx context.Context, p Person) (Person, error) {
	if p.ToleranceKg == 0 {
		p.ToleranceKg = DefaultToleranceKg
	}
	if err := p.validate(); err != nil {
		return Person{}, err
	}
	now := formatTime(s.now())
	res, err := s.q.ExecContext(ctx, `INSERT INTO persons (slug, name, sex, birth_date, tolerance_kg, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, p.Slug, p.Name, p.Sex, p.BirthDate, p.ToleranceKg, now, now)
	if err != nil {
		return Person{}, mapErr(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Person{}, err
	}
	return s.GetPerson(ctx, id)
}

// GetPerson returns the person with the given id.
func (s *Store) GetPerson(ctx context.Context, id int64) (Person, error) {
	p, err := scanPerson(s.q.QueryRowContext(ctx, `SELECT `+personColumns+` FROM persons WHERE id = ?`, id))
	return p, mapErr(err)
}

// GetPersonBySlug returns the person with the given slug.
func (s *Store) GetPersonBySlug(ctx context.Context, slug string) (Person, error) {
	p, err := scanPerson(s.q.QueryRowContext(ctx, `SELECT `+personColumns+` FROM persons WHERE slug = ?`, slug))
	return p, mapErr(err)
}

// ListPersons returns all persons ordered by name.
func (s *Store) ListPersons(ctx context.Context) ([]Person, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT `+personColumns+` FROM persons ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Person
	for rows.Next() {
		p, err := scanPerson(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdatePerson changes the profile fields of p.ID (slug, name, sex, birth
// date, tolerance) and bumps its data revision.
func (s *Store) UpdatePerson(ctx context.Context, p Person) error {
	if err := p.validate(); err != nil {
		return err
	}
	res, err := s.q.ExecContext(ctx, `UPDATE persons SET slug = ?, name = ?, sex = ?, birth_date = ?,
		tolerance_kg = ?, data_rev = data_rev + 1, updated_at = ? WHERE id = ?`,
		p.Slug, p.Name, p.Sex, p.BirthDate, p.ToleranceKg, formatTime(s.now()), p.ID)
	if err != nil {
		return mapErr(err)
	}
	return rowsAffected(res)
}

// DeletePerson removes the person and their height history. Their
// measurements are kept and become unassigned (back in the queue).
func (s *Store) DeletePerson(ctx context.Context, id int64) error {
	if s.tx {
		return s.deletePerson(ctx, id)
	}
	return s.InTx(ctx, func(tx *Store) error { return tx.deletePerson(ctx, id) })
}

func (s *Store) deletePerson(ctx context.Context, id int64) error {
	if _, err := s.q.ExecContext(ctx, `UPDATE measurements SET person_id = NULL, assignment_status = 'unassigned',
		assigned_at = NULL WHERE person_id = ?`, id); err != nil {
		return mapErr(err)
	}
	res, err := s.q.ExecContext(ctx, `DELETE FROM persons WHERE id = ?`, id)
	if err != nil {
		return mapErr(err)
	}
	return rowsAffected(res)
}

// PersonRevisions returns the data revision of every person. Comparing it
// with an earlier result tells which people's data changed, whichever process
// made the change.
func (s *Store) PersonRevisions(ctx context.Context) (map[int64]int64, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT id, data_rev FROM persons`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var id, rev int64
		if err := rows.Scan(&id, &rev); err != nil {
			return nil, err
		}
		out[id] = rev
	}
	return out, rows.Err()
}

// PersonStats summarises what is stored for a person.
type PersonStats struct {
	PersonID     int64
	Measurements int        // assigned (auto or manual) measurements
	FirstAt      *time.Time // earliest and latest of them
	LastAt       *time.Time
	Heights      int
}

// PersonStats returns the summary of every person.
func (s *Store) PersonStats(ctx context.Context) (map[int64]PersonStats, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT p.id,
		(SELECT COUNT(*) FROM measurements m WHERE m.person_id = p.id),
		(SELECT MIN(measured_at) FROM measurements m WHERE m.person_id = p.id),
		(SELECT MAX(measured_at) FROM measurements m WHERE m.person_id = p.id),
		(SELECT COUNT(*) FROM height_logs h WHERE h.person_id = p.id)
		FROM persons p`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]PersonStats{}
	for rows.Next() {
		var st PersonStats
		var first, last sql.NullString
		if err := rows.Scan(&st.PersonID, &st.Measurements, &first, &last, &st.Heights); err != nil {
			return nil, err
		}
		if st.FirstAt, err = parseNullTime(first); err != nil {
			return nil, err
		}
		if st.LastAt, err = parseNullTime(last); err != nil {
			return nil, err
		}
		out[st.PersonID] = st
	}
	return out, rows.Err()
}
