// Package okok decodes the broadcast frames of OKOK / Chipsea scales (the
// scales of the "OKOK International" app, Yoda0/Yoda1/ADV and kin). These
// scales never accept a connection: weight rides in the Manufacturer Specific
// Data of the advertisements.
//
// STATUS: PROVISIONAL. The layouts below come from public reverse-engineering
// (community projects and captured frames in the openScale issue tracker),
// not from a vendor document. The C0 family in 1/100 kg is verified on the
// owner's scale (2026-12-02: weights equal the display, final flag right;
// fixtures in okok_test.go); everything else is still unverified.
// Only what the public captures agree on is decoded:
//
//   - "C0" family: 15 bytes whose first byte is 0xC0 (the second byte, a
//     counter, is the high byte of the company id).
//     [0] 0xC0  [1] counter  [2..3] weight, big endian  [4..5] constant
//     (published as impedance, but it is 600.0 / 500.0 on every captured
//     unit, so it is NOT used as impedance; the owner's scale sends 0 right
//     after waking up, then 6000, barefoot too)  [6..7] product (0A 11 on the owner's
//     scale; NOT the temperature the display shows)  [8] properties
//     [9..14] the scale's own address (zeros on Yoda units).
//     Properties: top three bits 001, bit 0 = measurement final, bit 2 =
//     weight in 1/100 kg (else 1/10).
//   - "V20" family: company id 0x20CA, 21 bytes (CA 20 + 19):
//     [2..7] ... [8] properties [9] counter [10..11] weight big endian ...
//     [14] XOR of 0x20 and bytes [2..13] (see decodeV20). Properties 0x01,
//     0x04 or 0x05: bit 0 final, bit 2 = 1/100 kg.
//
// Not decoded on purpose: the V11 (0x11CA) and 0xF0FF dialects (no captures with
// known weights), pounds / stones / jin, encrypted frames, impedance. When a
// real scale is at hand, sniff it (`zygos sniff`) and extend the fixtures in
// okok_test.go before trusting this driver; see SPEC.md step 12.
package okok

import (
	"fmt"
	"strings"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
)

// Weights outside this range are noise or another device.
const (
	minWeightKg = 2.0
	maxWeightKg = 300.0
)

const (
	lenC0  = 15 // manufacturer data length of the C0 family
	lenV20 = 21 // 2 (company id) + 19
)

// Driver is the OKOK / Chipsea broadcast driver.
type Driver struct{}

// ID implements device.Driver.
func (Driver) ID() string { return "okok" }

type variant int

const (
	none variant = iota
	c0
	v20
)

func classify(m []byte) variant {
	switch {
	case len(m) == lenC0 && m[0] == 0xC0 && m[8]&0xE0 == 0x20:
		return c0
	case len(m) == lenV20 && m[0] == 0xCA && m[1] == 0x20:
		return v20
	}
	return none
}

// Match implements device.Driver: only frames that Decode would accept.
func (Driver) Match(a ble.Advertisement) (string, bool) {
	var family string
	switch classify(a.ManufacturerData) {
	case c0:
		family = "OKOK C0"
	case v20:
		family = "OKOK V20"
	default:
		return "", false
	}
	if _, err := (Driver{}).Decode(a); err != nil {
		return "", false
	}
	return modelName(family, a.LocalName), true
}

func modelName(family, name string) string {
	if name = strings.TrimSpace(name); name != "" {
		return fmt.Sprintf("%s (%s)", family, name)
	}
	return family
}

// Decode implements device.Driver.
func (Driver) Decode(a ble.Advertisement) (*device.Reading, error) {
	m := a.ManufacturerData
	switch classify(m) {
	case c0:
		return decodeC0(a, m)
	case v20:
		return decodeV20(a, m)
	}
	return nil, device.ErrUnsupported
}

func u16be(b []byte) int { return int(b[0])<<8 | int(b[1]) }

func decodeC0(a ble.Advertisement, m []byte) (*device.Reading, error) {
	props := m[8]
	var div float64
	var final bool
	switch props { // the values seen in real captures; anything else is refused instead of guessed
	case 0x20:
		div, final = 10, false
	case 0x21:
		div, final = 10, true
	case 0x24:
		div, final = 100, false
	case 0x25:
		div, final = 100, true
	default:
		return nil, device.ErrUnsupported
	}
	kg := float64(u16be(m[2:4])) / div
	return &device.Reading{
		At: a.At, WeightKg: kg, Final: final, Protocol: "okok-c0", Raw: append([]byte(nil), m...),
		Extra: map[string]any{"counter": int(m[1]), "r1_raw": u16be(m[4:6]), "properties": int(props)},
	}, nil
}

func decodeV20(a ble.Advertisement, m []byte) (*device.Reading, error) {
	p := m[2:] // payload after the company id, 19 bytes
	x := byte(0x20)
	for _, b := range p[:12] {
		x ^= b
	}
	if x != p[12] {
		return nil, fmt.Errorf("%w: checksum", device.ErrUnsupported)
	}
	var div float64
	var final bool
	switch p[6] {
	case 0x01:
		div, final = 10, true
	case 0x04:
		div, final = 100, false
	case 0x05:
		div, final = 100, true
	default:
		return nil, device.ErrUnsupported
	}
	return &device.Reading{
		At: a.At, WeightKg: float64(u16be(p[8:10])) / div, Final: final, Protocol: "okok-v20", Raw: append([]byte(nil), m...),
		Extra: map[string]any{"counter": int(p[7]), "r1_raw": u16be(p[10:12]), "properties": int(p[6])},
	}, nil
}

// PlausibleWeight reports whether a decoded weight can be a person on a scale.
func PlausibleWeight(kg float64) bool { return kg >= minWeightKg && kg <= maxWeightKg }
