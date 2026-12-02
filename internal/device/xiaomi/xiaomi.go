// Package xiaomi decodes the encrypted MiBeacon broadcasts of the newer Xiaomi
// scales: Smart Scale S200 (weight) and Body Composition Scale S400 / S400 Pro
// (weight, dual-frequency impedance, heart rate). The frames (Service Data of
// UUID 0xFE95) are encrypted with AES-128-CCM; decoding needs the scale's
// bindkey (from the Xiaomi cloud, e.g. with a token extractor) AND its MAC
// address (the frames do not carry it and macOS hides it), both entered by the
// user for the scale. The scale must have been added once in the Xiaomi Home
// (Mijia) app, otherwise it sends nothing.
//
// STATUS: PROVISIONAL. Layout and test vectors come from the xiaomi-ble
// library (Home Assistant) and ESPHome, see PROTOCOLS.md; not tried on a scale
// of the owner's yet.
package xiaomi

import (
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
)

// Config keys.
const (
	KeyBindkey = "bindkey"
	KeyMAC     = "mac"
)

const serviceUUID = "fe95"

type model struct {
	name string
	s400 bool
}

var products = map[uint16]model{
	0x30D9: {"Xiaomi Body Composition Scale S400", true},
	0x3BD5: {"Xiaomi Body Composition Scale S400", true},
	0x48CF: {"Xiaomi Body Composition Scale S400", true},
	0x4FC2: {"Xiaomi Body Composition Scale S400", true},
	0x4B05: {"Xiaomi Body Composition Scale S400 Pro", true},
	0x78BD: {"Xiaomi Body Composition Scale S400 Pro", true},
	0x45C9: {"Xiaomi Smart Scale S200", false},
	0x4C04: {"Xiaomi Smart Scale S200", false},
	0x4DCB: {"Xiaomi Smart Scale S200", false},
}

// Frame control bits.
const (
	fcEncrypted  = 0x0008
	fcMAC        = 0x0010
	fcCapability = 0x0020
	fcObject     = 0x0040
)

const (
	objS200 = 0x4E16
	objS400 = 0x6E16
	// An S400 weighing comes in two packets (weight + 50 kHz impedance, then
	// 250 kHz impedance); the first is remembered this long.
	pairWindow = 30 * time.Second
)

type pending struct {
	at     time.Time
	kg     float64
	impLow float64
	hr     *int
}

// Driver is the MiBeacon scale driver. It remembers the first packet of an
// S400 weighing per scale, so use one instance (New).
type Driver struct {
	mu   sync.Mutex
	last map[string]pending
}

// New creates the driver.
func New() *Driver { return &Driver{last: map[string]pending{}} }

// ID implements device.Driver.
func (*Driver) ID() string { return "xiaomi" }

// ConfigFields implements device.KeyedDriver.
func (*Driver) ConfigFields() []device.ConfigField {
	return []device.ConfigField{
		{Key: KeyBindkey, Pattern: `^[0-9a-fA-F]{32}$`, Secret: true},
		{Key: KeyMAC, Pattern: `^[0-9a-fA-F]{2}([:-]?[0-9a-fA-F]{2}){5}$`},
	}
}

func u16le(b []byte) uint16 { return uint16(b[0]) | uint16(b[1])<<8 }

// header is the parsed clear part of a frame.
type header struct {
	fc      uint16
	product uint16
	counter byte
	mac     []byte // reversed, when the frame carries it
	objects int    // offset of the object section
	model   model
}

func parseHeader(a ble.Advertisement) (*header, []byte, error) {
	d := a.ServiceDataFor(serviceUUID)
	if len(d) < 5 {
		return nil, nil, device.ErrUnsupported
	}
	h := &header{fc: u16le(d[0:2]), product: u16le(d[2:4]), counter: d[4], objects: 5}
	m, ok := products[h.product]
	if !ok || h.fc>>12 < 2 {
		return nil, nil, device.ErrUnsupported
	}
	h.model = m
	if h.fc&fcMAC != 0 {
		if len(d) < h.objects+6 {
			return nil, nil, device.ErrUnsupported
		}
		h.mac = d[h.objects : h.objects+6]
		h.objects += 6
	}
	if h.fc&fcCapability != 0 {
		if len(d) <= h.objects {
			return nil, nil, device.ErrUnsupported
		}
		capability := d[h.objects]
		h.objects++
		if capability&0x20 != 0 {
			h.objects++
		}
	}
	if h.objects > len(d) {
		return nil, nil, device.ErrUnsupported
	}
	return h, d, nil
}

// Match implements device.Driver: any frame of a known scale, with or without the key.
func (*Driver) Match(a ble.Advertisement) (string, bool) {
	h, _, err := parseHeader(a)
	if err != nil {
		return "", false
	}
	return h.model.name, true
}

// Decode implements device.Driver; without the configuration encrypted frames give ErrNeedsConfig.
func (d *Driver) Decode(a ble.Advertisement) (*device.Reading, error) { return d.DecodeWith(a, nil) }

// ParseMAC turns "AA:BB:CC:DD:EE:FF" (any separators or none) into 6 bytes.
func ParseMAC(s string) ([]byte, error) {
	s = strings.NewReplacer(":", "", "-", "", " ", "").Replace(s)
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 6 {
		return nil, fmt.Errorf("xiaomi: bad MAC address %q", s)
	}
	return b, nil
}

func reversed(b []byte) []byte {
	out := make([]byte, len(b))
	for i := range b {
		out[i] = b[len(b)-1-i]
	}
	return out
}

// DecodeWith implements device.KeyedDriver.
func (d *Driver) DecodeWith(a ble.Advertisement, cfg device.Config) (*device.Reading, error) {
	h, data, err := parseHeader(a)
	if err != nil {
		return nil, err
	}
	r := &device.Reading{
		At: a.At, Protocol: fmt.Sprintf("mibeacon-v%d", h.fc>>12), Raw: append([]byte(nil), data...),
		Extra: map[string]any{"product_id": int(h.product), "frame_counter": int(h.counter)},
	}
	if h.fc&fcObject == 0 {
		return r, nil // no measurement in this frame: the scale at rest
	}
	objects := data[h.objects:]
	if h.fc&fcEncrypted != 0 {
		if h.fc>>12 < 4 {
			return nil, device.ErrUnsupported // MiBeacon v2/v3 encryption: no scale is known to use it
		}
		key, err := hex.DecodeString(cfg[KeyBindkey])
		if err != nil || len(key) != 16 {
			return nil, fmt.Errorf("%w: bindkey", device.ErrNeedsConfig)
		}
		macRev := h.mac
		if macRev == nil {
			mac, err := ParseMAC(cfg[KeyMAC])
			if err != nil {
				return nil, fmt.Errorf("%w: MAC address", device.ErrNeedsConfig)
			}
			macRev = reversed(mac)
		}
		if len(objects) < 7+1 {
			return nil, device.ErrUnsupported
		}
		n := len(data)
		nonce := append(append(append([]byte{}, macRev...), data[2:5]...), data[n-7:n-4]...)
		plain, err := openCCM(key, nonce, data[h.objects:n-7], data[n-4:], []byte{0x11})
		if err != nil {
			return nil, fmt.Errorf("%w: frame does not decrypt (wrong bindkey or MAC address?)", device.ErrNeedsConfig)
		}
		objects = plain
	}
	for len(objects) >= 3 {
		id, size := u16le(objects[0:2]), int(objects[2])
		if len(objects) < 3+size {
			break
		}
		payload := objects[3 : 3+size]
		objects = objects[3+size:]
		switch {
		case id == objS200 && size >= 5:
			r.Extra["profile"] = int(payload[0])
			v := uint32(payload[1]) | uint32(payload[2])<<8 | uint32(payload[3])<<16 | uint32(payload[4])<<24
			r.WeightKg = float64(v) / 100
			r.Final = r.WeightKg > 0
			return r, nil
		case id == objS400 && size >= 5:
			r.Extra["profile"] = int(payload[0])
			v := uint32(payload[1]) | uint32(payload[2])<<8 | uint32(payload[3])<<16 | uint32(payload[4])<<24
			d.s400(a, r, v)
			return r, nil
		}
	}
	return r, nil
}

func ohms(tenths float64) *int {
	v := int(math.Round(tenths))
	return &v
}

// s400 turns one S400 value into a reading, pairing the two packets of a weighing.
func (d *Driver) s400(a ble.Advertisement, r *device.Reading, v uint32) {
	mass := v & 0x7FF
	if mass == 0x7FF { // "no weight" on the S400 Pro
		mass = 0
	}
	kg := float64(mass) / 10
	var hr *int
	if raw := int(v>>11) & 0x7F; raw >= 1 && raw <= 126 {
		bpm := raw + 50
		hr = &bpm
	}
	imp := float64(v>>18) / 10
	r.Extra["impedance_raw"] = imp
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case kg > 0 && imp > 0: // first packet: weight and 50 kHz impedance; the weighing goes on
		d.last[a.Address] = pending{at: a.At, kg: kg, impLow: imp, hr: hr}
		r.WeightKg, r.HeartRateBPM = kg, hr
	case kg == 0 && imp > 0: // second packet: 250 kHz impedance, the weighing is done
		p, ok := d.last[a.Address]
		if !ok || a.At.Sub(p.at) > pairWindow || a.At.Before(p.at) {
			return // the first packet was missed: nothing to store
		}
		r.WeightKg, r.Final = p.kg, true
		r.ImpedanceOhm, r.ImpedanceHighOhm = ohms(p.impLow), ohms(imp)
		r.HeartRateBPM = p.hr
		if hr != nil {
			r.HeartRateBPM = hr
		}
	case kg > 0: // weight without impedance (socks, shoes): done
		delete(d.last, a.Address)
		r.WeightKg, r.Final, r.HeartRateBPM = kg, true, hr
	default: // all zero: stepped off
		delete(d.last, a.Address)
	}
}
