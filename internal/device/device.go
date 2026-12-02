// Package device defines what a scale driver is: something that recognises
// the advertisements of one family of scales and decodes them into a Reading.
// Drivers live in sub-packages (okok); the registry tells which one a
// received advertisement belongs to. Nothing here talks Bluetooth.
package device

import (
	"context"
	"errors"
	"time"

	"github.com/heptau/zygos/internal/ble"
)

// ErrUnsupported is returned by Decode for a frame of a known family that the
// driver deliberately does not decode (an unverified variant, an unknown unit).
var ErrUnsupported = errors.New("device: unsupported frame")

// Reading is one decoded advertisement of a scale. Weight is always kilograms
// and impedance ohms, whatever the scale displays.
type Reading struct {
	At       time.Time
	WeightKg float64
	// ImpedanceOhm is nil unless the frame carries a trustworthy impedance.
	ImpedanceOhm     *int
	ImpedanceHighOhm *int
	HeartRateBPM     *int
	// Final is true when the scale says the measurement is finished (the
	// weight settled); false for frames sent while the weight still moves.
	Final bool
	// Protocol names the variant that was decoded, e.g. "okok-c0".
	Protocol string
	// Raw is the manufacturer data as received.
	Raw []byte
	// Extra holds values without a column of their own (for diagnostics).
	Extra map[string]any
}

// Driver recognises and decodes one family of scales.
type Driver interface {
	// ID is the stable name stored with devices and measurements ("okok").
	ID() string
	// Match reports whether the advertisement is a frame of this family and a
	// model description for it. It must be cheap and must not accept
	// frames it cannot decode.
	Match(a ble.Advertisement) (model string, ok bool)
	// Decode turns a matched advertisement into a Reading.
	Decode(a ble.Advertisement) (*Reading, error)
}

// Registry is a set of drivers.
type Registry struct{ drivers []Driver }

// NewRegistry creates a registry of the given drivers.
func NewRegistry(drivers ...Driver) *Registry { return &Registry{drivers: drivers} }

// Identify returns the driver that recognises the advertisement.
func (r *Registry) Identify(a ble.Advertisement) (d Driver, model string, ok bool) {
	for _, d := range r.drivers {
		if model, ok := d.Match(a); ok {
			return d, model, true
		}
	}
	return nil, "", false
}

// Drivers lists the registered drivers.
func (r *Registry) Drivers() []Driver { return append([]Driver(nil), r.drivers...) }

// Config holds per-scale values: entered by the user (the bindkey and MAC of
// an encrypted Xiaomi scale) or kept by a driver between connections (the
// user slot and consent code it registered on a Beurer scale). Stored with the
// scale (store.Device.Config); never exported.
type Config map[string]string

// ErrNeedsConfig is returned by a KeyedDriver while the scale's Config lacks a
// value the user has to enter (e.g. the bindkey).
var ErrNeedsConfig = errors.New("device: scale needs configuration")

// ConfigField describes a value the user enters for a scale of a KeyedDriver.
type ConfigField struct {
	Key string // the Config key ("bindkey")
	// Pattern validates the value (anchored regular expression).
	Pattern string
	// Secret values are not sent back to the GUI in full.
	Secret bool
}

// KeyedDriver decodes broadcasts that need per-scale configuration (an
// encrypted Xiaomi scale). Match recognises the frames without it; Decode
// without it returns ErrNeedsConfig.
type KeyedDriver interface {
	Driver
	ConfigFields() []ConfigField
	DecodeWith(a ble.Advertisement, cfg Config) (*Reading, error)
}

// Session is what a Connectable driver gets for one connection.
type Session struct {
	Link ble.GATT
	// Config is the scale's stored configuration; SaveConfig replaces it
	// (the driver keeps e.g. a registered user slot there).
	Config     Config
	SaveConfig func(Config) error
	// Emit hands over a reading: frames while the weight settles (Final false)
	// and the finished measurement (Final true).
	Emit func(Reading)
	// Logf reports protocol progress and problems for diagnostics.
	Logf func(format string, args ...any)
}

// Connectable is a driver of scales that send their measurements only over a
// GATT connection. Match recognises their advertisements (Decode returns
// ErrUnsupported); the pipeline connects to an approved scale when it
// advertises and runs Measure.
type Connectable interface {
	Driver
	// Services lists the GATT services to discover for the advertisement.
	Services(a ble.Advertisement) []string
	// Measure talks to the scale until the measurement is done or the link
	// drops. It returns nil after a normal end.
	Measure(ctx context.Context, a ble.Advertisement, s Session) error
}
