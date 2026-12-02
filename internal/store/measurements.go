package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Measurement sources and assignment statuses.
const (
	SourceBLE    = "ble"
	SourceManual = "manual"
	SourceImport = "import"

	StatusAuto       = "auto"       // matched to a person by the matcher
	StatusManual     = "manual"     // assigned by the user (or by an import naming the person)
	StatusUnassigned = "unassigned" // waiting in the queue
	StatusIgnored    = "ignored"    // kept, but counted for nobody (e.g. a visitor)
)

// Measurement is one raw reading. Nullable quantities are pointers: nil
// means the device did not send them. Weight is kg, impedance Ω, heart rate bpm.
type Measurement struct {
	ID         int64
	MeasuredAt time.Time
	ReceivedAt time.Time
	Source     string
	DeviceID   *int64

	PersonID   *int64
	Status     string
	AssignedAt *time.Time

	WeightKg         float64
	ImpedanceOhm     *int
	ImpedanceHighOhm *int
	HeartRateBPM     *int
	ExtraJSON        string

	Driver          string
	ProtocolVersion string
	RawPayload      string // hex as received; empty for manual/imported readings

	Note      string
	Tags      []string // from Tags, in that order
	ImportRef string   // idempotency key of an import; empty if none
}

func (m *Measurement) validate() error {
	switch m.Source {
	case SourceBLE, SourceManual, SourceImport:
	default:
		return invalid("measurement source %q", m.Source)
	}
	if m.WeightKg <= 0 || m.WeightKg > 700 {
		return invalid("weight %.2f kg is out of range", m.WeightKg)
	}
	if m.MeasuredAt.IsZero() {
		return invalid("measurement time is missing")
	}
	if v := m.ImpedanceOhm; v != nil && (*v <= 0 || *v > 3000) {
		return invalid("impedance %d Ω is out of range", *v)
	}
	if v := m.ImpedanceHighOhm; v != nil && (*v <= 0 || *v > 3000) {
		return invalid("high-frequency impedance %d Ω is out of range", *v)
	}
	if v := m.HeartRateBPM; v != nil && (*v < 20 || *v > 250) {
		return invalid("heart rate %d bpm is out of range", *v)
	}
	return checkAssignment(m.PersonID, m.Status)
}

func checkAssignment(personID *int64, status string) error {
	switch status {
	case StatusAuto, StatusManual:
		if personID == nil {
			return invalid("status %q needs a person", status)
		}
	case StatusUnassigned, StatusIgnored:
		if personID != nil {
			return invalid("status %q must not have a person", status)
		}
	default:
		return invalid("assignment status %q", status)
	}
	return nil
}

const measurementColumns = `id, measured_at, received_at, source, device_id, person_id, assignment_status, assigned_at,
	weight_kg, impedance_ohm, impedance_high_ohm, heart_rate_bpm, COALESCE(extra_json, ''),
	COALESCE(driver, ''), COALESCE(protocol_version, ''), COALESCE(raw_payload, ''), COALESCE(note, ''), tags, COALESCE(import_ref, '')`

func scanMeasurement(sc interface{ Scan(...any) error }) (Measurement, error) {
	var m Measurement
	var measured, received string
	var device, person, imp, impHigh, hr sql.NullInt64
	var assigned sql.NullString
	var tags string
	if err := sc.Scan(&m.ID, &measured, &received, &m.Source, &device, &person, &m.Status, &assigned,
		&m.WeightKg, &imp, &impHigh, &hr, &m.ExtraJSON, &m.Driver, &m.ProtocolVersion, &m.RawPayload, &m.Note, &tags, &m.ImportRef); err != nil {
		return Measurement{}, err
	}
	m.Tags = splitTags(tags)
	var err error
	if m.MeasuredAt, err = parseTime(measured); err != nil {
		return Measurement{}, err
	}
	if m.ReceivedAt, err = parseTime(received); err != nil {
		return Measurement{}, err
	}
	if m.AssignedAt, err = parseNullTime(assigned); err != nil {
		return Measurement{}, err
	}
	m.DeviceID, m.PersonID = int64Ptr(device), int64Ptr(person)
	m.ImpedanceOhm, m.ImpedanceHighOhm, m.HeartRateBPM = intPtr(imp), intPtr(impHigh), intPtr(hr)
	return m, nil
}

// InsertMeasurement stores a reading and returns it with its id. An empty
// Status means unassigned (no person) and ReceivedAt defaults to now. A
// repeated ImportRef yields ErrDuplicate.
func (s *Store) InsertMeasurement(ctx context.Context, m Measurement) (Measurement, error) {
	if m.Status == "" && m.PersonID == nil {
		m.Status = StatusUnassigned
	}
	if m.ReceivedAt.IsZero() {
		m.ReceivedAt = s.now()
	}
	if err := m.validate(); err != nil {
		return Measurement{}, err
	}
	tags, err := NormalizeTags(m.Tags)
	if err != nil {
		return Measurement{}, err
	}
	var assignedAt sql.NullString
	if m.PersonID != nil {
		assignedAt = nullString(formatTime(s.now()))
	}
	res, err := s.q.ExecContext(ctx, `INSERT INTO measurements (measured_at, received_at, source, device_id, person_id,
		assignment_status, assigned_at, weight_kg, impedance_ohm, impedance_high_ohm, heart_rate_bpm, extra_json,
		driver, protocol_version, raw_payload, note, tags, import_ref)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		formatTime(m.MeasuredAt), formatTime(m.ReceivedAt), m.Source, nullInt64(m.DeviceID), nullInt64(m.PersonID),
		m.Status, assignedAt, m.WeightKg, nullInt(m.ImpedanceOhm), nullInt(m.ImpedanceHighOhm), nullInt(m.HeartRateBPM),
		nullString(m.ExtraJSON), nullString(m.Driver), nullString(m.ProtocolVersion), nullString(m.RawPayload),
		nullString(m.Note), joinTags(tags), nullString(m.ImportRef))
	if err != nil {
		return Measurement{}, mapErr(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Measurement{}, err
	}
	return s.GetMeasurement(ctx, id)
}

// GetMeasurement returns a measurement by id.
func (s *Store) GetMeasurement(ctx context.Context, id int64) (Measurement, error) {
	m, err := scanMeasurement(s.q.QueryRowContext(ctx, `SELECT `+measurementColumns+` FROM measurements WHERE id = ?`, id))
	return m, mapErr(err)
}

// MeasurementFilter selects measurements; zero fields do not filter.
type MeasurementFilter struct {
	PersonID *int64
	DeviceID *int64
	Statuses []string   // any of
	From     *time.Time // measured_at >= From
	To       *time.Time // measured_at < To
	Limit    int        // 0 = no limit
	Asc      bool       // oldest first (default newest first)
}

// ListMeasurements returns measurements matching f.
func (s *Store) ListMeasurements(ctx context.Context, f MeasurementFilter) ([]Measurement, error) {
	var where []string
	var args []any
	if f.PersonID != nil {
		where = append(where, "person_id = ?")
		args = append(args, *f.PersonID)
	}
	if f.DeviceID != nil {
		where = append(where, "device_id = ?")
		args = append(args, *f.DeviceID)
	}
	if len(f.Statuses) > 0 {
		where = append(where, "assignment_status IN ("+strings.TrimSuffix(strings.Repeat("?,", len(f.Statuses)), ",")+")")
		for _, st := range f.Statuses {
			args = append(args, st)
		}
	}
	if f.From != nil {
		where = append(where, "measured_at >= ?")
		args = append(args, formatTime(*f.From))
	}
	if f.To != nil {
		where = append(where, "measured_at < ?")
		args = append(args, formatTime(*f.To))
	}
	q := `SELECT ` + measurementColumns + ` FROM measurements`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	if f.Asc {
		q += " ORDER BY measured_at, id"
	} else {
		q += " ORDER BY measured_at DESC, id DESC"
	}
	if f.Limit > 0 {
		q += " LIMIT ?"
		args = append(args, f.Limit)
	}
	rows, err := s.q.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Measurement
	for rows.Next() {
		m, err := scanMeasurement(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetAssignment changes who a measurement belongs to: auto/manual with a
// person, or unassigned/ignored without one.
func (s *Store) SetAssignment(ctx context.Context, id int64, personID *int64, status string) error {
	if err := checkAssignment(personID, status); err != nil {
		return err
	}
	var assignedAt sql.NullString
	if personID != nil {
		assignedAt = nullString(formatTime(s.now()))
	}
	res, err := s.q.ExecContext(ctx, `UPDATE measurements SET person_id = ?, assignment_status = ?, assigned_at = ? WHERE id = ?`,
		nullInt64(personID), status, assignedAt, id)
	if err != nil {
		return mapErr(err)
	}
	return rowsAffected(res)
}

// DeleteMeasurement permanently removes a measurement.
func (s *Store) DeleteMeasurement(ctx context.Context, id int64) error {
	res, err := s.q.ExecContext(ctx, `DELETE FROM measurements WHERE id = ?`, id)
	if err != nil {
		return mapErr(err)
	}
	return rowsAffected(res)
}

// CountByStatus returns the number of measurements per assignment status.
func (s *Store) CountByStatus(ctx context.Context) (map[string]int, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT assignment_status, COUNT(*) FROM measurements GROUP BY assignment_status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return nil, err
		}
		out[st] = n
	}
	return out, rows.Err()
}
