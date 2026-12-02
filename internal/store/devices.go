package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"time"
)

// Device statuses. Measurements are stored only from approved devices.
const (
	DevicePending  = "pending"
	DeviceApproved = "approved"
	DeviceIgnored  = "ignored"
)

// Device is a scale (or other device) the scanner has seen.
type Device struct {
	ID      int64
	Driver  string
	Address string // MAC, or CoreBluetooth UUID on macOS
	Model   string
	Name    string
	Status  string
	// Calibration: corrected weight = raw * WeightScaleFactor + WeightOffsetKg.
	WeightOffsetKg    float64
	WeightScaleFactor float64
	FirstSeenAt       time.Time
	LastSeenAt        time.Time
	// Config: per-scale values of the driver (device.Config); never exported.
	Config map[string]string
}

const deviceColumns = `id, driver, address, COALESCE(model, ''), name, status, weight_offset_kg, weight_scale_factor, first_seen_at, last_seen_at, config`

func scanDevice(sc interface{ Scan(...any) error }) (Device, error) {
	var d Device
	var first, last, cfg string
	if err := sc.Scan(&d.ID, &d.Driver, &d.Address, &d.Model, &d.Name, &d.Status, &d.WeightOffsetKg, &d.WeightScaleFactor, &first, &last, &cfg); err != nil {
		return Device{}, err
	}
	d.Config = map[string]string{}
	if err := json.Unmarshal([]byte(cfg), &d.Config); err != nil {
		return Device{}, fmt.Errorf("store: device %d config: %w", d.ID, err)
	}
	var err error
	if d.FirstSeenAt, err = parseTime(first); err != nil {
		return Device{}, err
	}
	if d.LastSeenAt, err = parseTime(last); err != nil {
		return Device{}, err
	}
	return d, nil
}

// TouchDevice records that a device was seen: it creates it as pending when
// unknown (created is then true) and refreshes last-seen time and model
// otherwise. The returned Device carries the current status.
func (s *Store) TouchDevice(ctx context.Context, driver, address, model string, at time.Time) (d Device, created bool, err error) {
	if driver == "" || address == "" {
		return Device{}, false, invalid("device driver and address are required")
	}
	name := model
	if name == "" {
		name = address
	}
	ts := formatTime(at)
	res, err := s.q.ExecContext(ctx, `INSERT INTO devices (driver, address, model, name, first_seen_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (driver, address) DO NOTHING`, driver, address, nullString(model), name, ts, ts)
	if err != nil {
		return Device{}, false, mapErr(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Device{}, false, err
	}
	created = n > 0
	if !created {
		if _, err := s.q.ExecContext(ctx, `UPDATE devices SET last_seen_at = max(last_seen_at, ?),
			model = COALESCE(NULLIF(?, ''), model) WHERE driver = ? AND address = ?`, ts, model, driver, address); err != nil {
			return Device{}, false, mapErr(err)
		}
	}
	d, err = scanDevice(s.q.QueryRowContext(ctx, `SELECT `+deviceColumns+` FROM devices WHERE driver = ? AND address = ?`, driver, address))
	return d, created, mapErr(err)
}

// GetDevice returns a device by id.
func (s *Store) GetDevice(ctx context.Context, id int64) (Device, error) {
	d, err := scanDevice(s.q.QueryRowContext(ctx, `SELECT `+deviceColumns+` FROM devices WHERE id = ?`, id))
	return d, mapErr(err)
}

// ListDevices returns all devices, most recently seen first.
func (s *Store) ListDevices(ctx context.Context) ([]Device, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT `+deviceColumns+` FROM devices ORDER BY last_seen_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SetDeviceStatus approves, ignores or resets (pending) a device.
func (s *Store) SetDeviceStatus(ctx context.Context, id int64, status string) error {
	res, err := s.q.ExecContext(ctx, `UPDATE devices SET status = ? WHERE id = ?`, status, id)
	if err != nil {
		return mapErr(err)
	}
	return rowsAffected(res)
}

// SetDeviceConfig replaces the configuration of a device (empty values are dropped).
func (s *Store) SetDeviceConfig(ctx context.Context, id int64, cfg map[string]string) error {
	clean := map[string]string{}
	for k, v := range cfg {
		if k == "" {
			return invalid("device config key is empty")
		}
		if v != "" {
			clean[k] = v
		}
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return err
	}
	res, err := s.q.ExecContext(ctx, `UPDATE devices SET config = ? WHERE id = ?`, string(raw), id)
	if err != nil {
		return mapErr(err)
	}
	return rowsAffected(res)
}

// RenameDevice sets the user-visible name of a device.
func (s *Store) RenameDevice(ctx context.Context, id int64, name string) error {
	if name == "" {
		return invalid("device name is empty")
	}
	res, err := s.q.ExecContext(ctx, `UPDATE devices SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		return mapErr(err)
	}
	return rowsAffected(res)
}

// UpdateDeviceCalibration sets the calibration of a scale. The offset must be
// within ±20 kg and the factor within 0.5-1.5. Stored measurements stay raw;
// the data revision of every person measured on this device is bumped so
// exports are regenerated.
func (s *Store) UpdateDeviceCalibration(ctx context.Context, id int64, offsetKg, scaleFactor float64) error {
	if offsetKg < -20 || offsetKg > 20 || math.IsNaN(offsetKg) {
		return invalid("weight offset %.2f kg is out of range ±20", offsetKg)
	}
	if scaleFactor < 0.5 || scaleFactor > 1.5 || math.IsNaN(scaleFactor) {
		return invalid("weight scale factor %.4f is out of range 0.5-1.5", scaleFactor)
	}
	res, err := s.q.ExecContext(ctx, `UPDATE devices SET weight_offset_kg = ?, weight_scale_factor = ? WHERE id = ?`,
		offsetKg, scaleFactor, id)
	if err != nil {
		return mapErr(err)
	}
	return rowsAffected(res)
}

// DeleteDevice removes a device that has no measurements; one that has is
// refused with ErrInvalid (ON DELETE RESTRICT), so that a stored raw weight
// never loses the calibration it needs. Ignore the device instead.
func (s *Store) DeleteDevice(ctx context.Context, id int64) error {
	res, err := s.q.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, id)
	if err != nil {
		return mapErr(err)
	}
	return rowsAffected(res)
}

// DeviceStats summarises the measurements taken on a device.
type DeviceStats struct {
	DeviceID     int64
	Measurements int
	LastAt       *time.Time
}

// DeviceStats returns the summary of every device.
func (s *Store) DeviceStats(ctx context.Context) (map[int64]DeviceStats, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT d.id,
		(SELECT COUNT(*) FROM measurements m WHERE m.device_id = d.id),
		(SELECT MAX(measured_at) FROM measurements m WHERE m.device_id = d.id) FROM devices d`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]DeviceStats{}
	for rows.Next() {
		var st DeviceStats
		var last sql.NullString
		if err := rows.Scan(&st.DeviceID, &st.Measurements, &last); err != nil {
			return nil, err
		}
		if st.LastAt, err = parseNullTime(last); err != nil {
			return nil, err
		}
		out[st.DeviceID] = st
	}
	return out, rows.Err()
}
