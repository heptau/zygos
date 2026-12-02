package store

import (
	"context"
	"database/sql"
	"errors"
)

// Setting returns the value stored under key, or ErrNotFound.
func (s *Store) Setting(ctx context.Context, key string) ([]byte, error) {
	var v []byte
	err := s.q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return v, err
}

// SettingString is Setting for text values; a missing key yields def.
func (s *Store) SettingString(ctx context.Context, key, def string) (string, error) {
	v, err := s.Setting(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return def, nil
	}
	if err != nil {
		return "", err
	}
	return string(v), nil
}

// SetSetting stores value under key.
func (s *Store) SetSetting(ctx context.Context, key string, value []byte) error {
	if key == "" {
		return invalid("setting key is empty")
	}
	_, err := s.q.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return mapErr(err)
}

// SetSettingString stores a text value.
func (s *Store) SetSettingString(ctx context.Context, key, value string) error {
	return s.SetSetting(ctx, key, []byte(value))
}

// DeleteSetting removes a key; a missing key is not an error.
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.q.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
	return err
}
