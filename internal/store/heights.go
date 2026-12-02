package store

import (
	"context"
	"time"
)

// HeightLog is one measured height of a person on a given day.
type HeightLog struct {
	ID         int64
	PersonID   int64
	MeasuredAt string // YYYY-MM-DD
	HeightCm   float64
}

// UpsertHeight records the height of a person on a day, replacing an
// existing record of the same day.
func (s *Store) UpsertHeight(ctx context.Context, personID int64, date string, heightCm float64) error {
	if _, err := time.Parse(dateLayout, date); err != nil {
		return invalid("height date %q must be YYYY-MM-DD", date)
	}
	if heightCm < 30 || heightCm > 260 {
		return invalid("height %.1f cm is out of range 30-260", heightCm)
	}
	_, err := s.q.ExecContext(ctx, `INSERT INTO height_logs (person_id, measured_at, height_cm) VALUES (?, ?, ?)
		ON CONFLICT (person_id, measured_at) DO UPDATE SET height_cm = excluded.height_cm`, personID, date, heightCm)
	return mapErr(err)
}

// ListHeights returns the height history of a person, oldest first.
func (s *Store) ListHeights(ctx context.Context, personID int64) ([]HeightLog, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT id, person_id, measured_at, height_cm FROM height_logs
		WHERE person_id = ? ORDER BY measured_at`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HeightLog
	for rows.Next() {
		var h HeightLog
		if err := rows.Scan(&h.ID, &h.PersonID, &h.MeasuredAt, &h.HeightCm); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// DeleteHeight removes one height record.
func (s *Store) DeleteHeight(ctx context.Context, id int64) error {
	res, err := s.q.ExecContext(ctx, `DELETE FROM height_logs WHERE id = ?`, id)
	if err != nil {
		return mapErr(err)
	}
	return rowsAffected(res)
}
