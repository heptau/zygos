package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"

	"github.com/heptau/zygos/internal/device"
	"github.com/heptau/zygos/internal/store"
)

func (a *API) scaleDTOs() ([]ScaleDTO, error) {
	devs, err := a.st.ListDevices(ctx())
	if err != nil {
		return nil, err
	}
	stats, err := a.st.DeviceStats(ctx())
	if err != nil {
		return nil, err
	}
	out := make([]ScaleDTO, 0, len(devs))
	for _, d := range devs {
		s := stats[d.ID]
		out = append(out, ScaleDTO{ID: d.ID, Name: d.Name, Driver: d.Driver, Address: d.Address, Model: d.Model, Status: d.Status,
			OffsetKg: d.WeightOffsetKg, ScaleFactor: d.WeightScaleFactor, LastSeenAt: ts(d.LastSeenAt),
			Measurements: s.Measurements, LastReadingAt: tsPtr(s.LastAt), Config: []ScaleConfigDTO{}})
		dto := &out[len(out)-1]
		drv := a.driver(d.Driver)
		if _, ok := drv.(device.Connectable); ok {
			dto.Connects = true
		}
		if kd, ok := drv.(device.KeyedDriver); ok {
			for _, f := range kd.ConfigFields() {
				c := ScaleConfigDTO{Key: f.Key, Set: d.Config[f.Key] != "", Secret: f.Secret, Pattern: f.Pattern}
				if !f.Secret {
					c.Value = d.Config[f.Key]
				}
				dto.Config = append(dto.Config, c)
			}
		}
	}
	return out, nil
}

// driver returns the registered driver with the id, or nil.
func (a *API) driver(id string) device.Driver {
	if a.cfg.Registry == nil {
		return nil
	}
	for _, d := range a.cfg.Registry.Drivers() {
		if d.ID() == id {
			return d
		}
	}
	return nil
}

// SetScaleConfig sets values the user enters for a scale (see ScaleDTO.Config).
// A key missing from values is kept; an empty value removes it. Values the
// driver keeps itself are never touched.
func (a *API) SetScaleConfig(id int64, values map[string]string) (ScaleDTO, error) {
	d, err := a.st.GetDevice(ctx(), id)
	if err != nil {
		return ScaleDTO{}, fail(err)
	}
	kd, ok := a.driver(d.Driver).(device.KeyedDriver)
	if !ok {
		return ScaleDTO{}, userError("invalid", "this scale has no settings")
	}
	fields := map[string]device.ConfigField{}
	for _, f := range kd.ConfigFields() {
		fields[f.Key] = f
	}
	cfg := map[string]string{}
	for k, v := range d.Config {
		cfg[k] = v
	}
	for k, v := range values {
		f, ok := fields[k]
		if !ok {
			return ScaleDTO{}, userError("invalid", "unknown setting "+k)
		}
		v = strings.TrimSpace(v)
		if v != "" && !regexp.MustCompile(f.Pattern).MatchString(v) {
			return ScaleDTO{}, userError("invalid_"+k, "invalid value of "+k)
		}
		cfg[k] = v
	}
	if err := a.st.SetDeviceConfig(ctx(), id, cfg); err != nil {
		return ScaleDTO{}, fail(err)
	}
	a.changed("scales")
	return a.scale(id)
}

// Scales lists the known scales with their calibration, most recently seen first.
func (a *API) Scales() ([]ScaleDTO, error) {
	out, err := a.scaleDTOs()
	return out, fail(err)
}

func (a *API) scale(id int64) (ScaleDTO, error) {
	all, err := a.scaleDTOs()
	if err != nil {
		return ScaleDTO{}, fail(err)
	}
	for _, s := range all {
		if s.ID == id {
			return s, nil
		}
	}
	return ScaleDTO{}, userError("not_found", "scale not found")
}

// SetScaleStatus approves, ignores or resets (pending) a scale. Readings are
// stored only from approved scales.
func (a *API) SetScaleStatus(id int64, status string) (ScaleDTO, error) {
	if err := a.st.SetDeviceStatus(ctx(), id, status); err != nil {
		return ScaleDTO{}, fail(err)
	}
	a.changed("scales")
	return a.scale(id)
}

// RenameScale sets the name of a scale.
func (a *API) RenameScale(id int64, name string) (ScaleDTO, error) {
	if err := a.st.RenameDevice(ctx(), id, strings.TrimSpace(name)); err != nil {
		return ScaleDTO{}, fail(err)
	}
	a.changed("scales")
	return a.scale(id)
}

// SetCalibration sets offset and scale factor of a scale: corrected weight =
// raw x factor + offset. Stored readings stay raw; everything derived from
// them is recomputed and the exports of the affected people are rewritten.
func (a *API) SetCalibration(id int64, offsetKg, scaleFactor float64) (ScaleDTO, error) {
	if err := a.st.UpdateDeviceCalibration(ctx(), id, offsetKg, scaleFactor); err != nil {
		return ScaleDTO{}, fail(err)
	}
	a.changed("scales", "measurements")
	return a.scale(id)
}

// CalibrateFromReference sets the offset so that the latest reading of the
// scale becomes trueKg (the known weight that was on it), keeping the factor.
func (a *API) CalibrateFromReference(id int64, trueKg float64) (ScaleDTO, error) {
	d, err := a.st.GetDevice(ctx(), id)
	if err != nil {
		return ScaleDTO{}, fail(err)
	}
	ms, err := a.st.ListMeasurements(ctx(), store.MeasurementFilter{DeviceID: &id, Limit: 1})
	if err != nil {
		return ScaleDTO{}, fail(err)
	}
	if len(ms) == 0 {
		return ScaleDTO{}, userError("no_reading", "the scale has no reading yet: weigh the known weight on it first")
	}
	return a.SetCalibration(id, trueKg-ms[0].WeightKg*d.WeightScaleFactor, d.WeightScaleFactor)
}

// AddManualScale registers a scale by hand, for hand-typed measurements
// that should be calibrated, or for trying things out.
func (a *API) AddManualScale(name string) (ScaleDTO, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return ScaleDTO{}, userError("invalid", "scale name is empty")
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return ScaleDTO{}, err
	}
	d, _, err := a.st.TouchDevice(ctx(), "manual", hex.EncodeToString(id[:]), "", a.now())
	if err != nil {
		return ScaleDTO{}, fail(err)
	}
	if err := a.st.RenameDevice(ctx(), d.ID, name); err != nil {
		return ScaleDTO{}, fail(err)
	}
	if err := a.st.SetDeviceStatus(ctx(), d.ID, store.DeviceApproved); err != nil {
		return ScaleDTO{}, fail(err)
	}
	a.changed("scales")
	return a.scale(d.ID)
}

// DeleteScale removes a scale without measurements; one that has some can
// only be ignored (its stored raw weights need its calibration).
func (a *API) DeleteScale(id int64) error {
	if err := a.st.DeleteDevice(ctx(), id); err != nil {
		if errors.Is(err, store.ErrInvalid) {
			return userError("scale_in_use", "a scale with measurements cannot be deleted; ignore it instead")
		}
		return fail(err)
	}
	a.changed("scales")
	return nil
}
