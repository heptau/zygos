// Package miscale decodes the unencrypted broadcast frames of the older
// Xiaomi scales. None of them needs a connection or a key:
//
//   - Mi Body Composition Scale 2 (XMTZC05HM, advertised as "MIBFS"): weight
//     and, when measured barefoot, impedance in the Service Data of UUID 0x181B;
//   - Mi Smart Scale (XMTZC01HM) and Mi Smart Scale 2 (XMTZC04HM), weight only,
//     Service Data of UUID 0x181D (see decodeV1).
//
// The newer S200 / S400 encrypt their frames: package xiaomi.
//
// STATUS: PROVISIONAL. The layout comes from public reverse-engineering (the
// ipanalytics "Xiaomi-Scale-Unlocked-Reverse-Engineering" project, ESPHome's
// xiaomi_miscale, openScale, a ble-scale-sync issue), not from a vendor
// document, and has not been tried on a scale of the owner's yet. Only what the
// sources agree on is decoded:
//
//	[0]      control byte: 0x02 = kilograms (0x03 = pounds, not decoded)
//	[1]      flags: 0x02 impedance present, 0x20 weight stabilized,
//	         0x80 load removed (nobody on the scale), 0x04 seen in normal
//	         frames with no known meaning
//	[2..3]   year, little endian; [4..8] month day hour minute second
//	         (the scale's own clock, 1970 until a vendor app sets it: not used)
//	[9..10]  impedance in ohms, little endian (0xFFFD = absent)
//	[11..12] weight, little endian, 1/200 kg
//
// A weighing: frames with a moving weight, then stabilized frames, then (only
// barefoot, after a few seconds) a stabilized frame with impedance. The frame
// with impedance is the final one; without it the weighing tracker stores the
// steady weight when the person steps off (session.Config.Idle). Frames with
// any other flag bit (date invalid / catty unit are both attributed to 0x40 by
// different sources), pounds and the older Mi Scale (0x181D) are refused
// instead of guessed. Verify with `zygos sniff` and real fixtures (SPEC.md
// step 12) before trusting body composition from it.
package miscale

import (
	"fmt"
	"strings"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
)

const (
	frameLen = 13
	unitKg   = 0x02

	flagImpedance = 0x02
	flagUnknown04 = 0x04
	flagStable    = 0x20
	flagRemoved   = 0x80
	knownFlags    = flagImpedance | flagUnknown04 | flagStable | flagRemoved

	impedanceAbsent = 0xFFFD
	// Impedances outside this range are not a body (ESPHome rejects 0 and >= 3000).
	minImpedanceOhm = 1
	maxImpedanceOhm = 2999
)

// Driver is the Mi Body Composition Scale 2 broadcast driver.
type Driver struct{}

// ID implements device.Driver.
func (Driver) ID() string { return "miscale" }

// serviceData returns the 0x181B service data of the advertisement. UUIDs come
// as "181b" or in the full 128-bit form, in any case.
func serviceData(a ble.Advertisement) []byte {
	for _, sd := range a.ServiceData {
		u := strings.ToLower(sd.UUID)
		if u == "181b" || u == "0x181b" || u == "0000181b-0000-1000-8000-00805f9b34fb" {
			return sd.Data
		}
	}
	return nil
}

// Match implements device.Driver: only frames that Decode would accept.
func (Driver) Match(a ble.Advertisement) (string, bool) {
	r, err := (Driver{}).Decode(a)
	if err != nil {
		return "", false
	}
	model := "Mi Body Composition Scale 2"
	if r.Protocol == "miscale-181d" {
		model = "Mi Smart Scale"
	}
	if name := strings.TrimSpace(a.LocalName); name != "" {
		model = fmt.Sprintf("%s (%s)", model, name)
	}
	return model, true
}

func u16le(b []byte) int { return int(b[0]) | int(b[1])<<8 }

// Decode implements device.Driver.
func (Driver) Decode(a ble.Advertisement) (*device.Reading, error) {
	if v1 := a.ServiceDataFor("181d"); v1 != nil {
		return decodeV1(a, v1)
	}
	m := serviceData(a)
	if len(m) != frameLen || m[0] != unitKg || m[1]&^knownFlags != 0 {
		return nil, device.ErrUnsupported
	}
	flags := m[1]
	r := &device.Reading{
		At: a.At, Protocol: "miscale-181b", Raw: append([]byte(nil), m...),
		Extra: map[string]any{
			"flags": int(flags),
			"scale_time": fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02d",
				u16le(m[2:4]), m[4], m[5], m[6], m[7], m[8]),
		},
	}
	if flags&flagRemoved != 0 {
		// The scale still shows the last result, but nobody stands on it.
		r.Extra["removed_kg"] = float64(u16le(m[11:13])) / 200
		return r, nil
	}
	r.WeightKg = float64(u16le(m[11:13])) / 200
	stable := flags&flagStable != 0
	if stable && flags&flagImpedance != 0 {
		r.Final = true
		imp := u16le(m[9:11])
		r.Extra["impedance_raw"] = imp
		if imp != impedanceAbsent && imp >= minImpedanceOhm && imp <= maxImpedanceOhm {
			r.ImpedanceOhm = &imp
		}
	}
	r.Extra["stable"] = stable
	return r, nil
}

// Mi Smart Scale (XMTZC01HM, XMTZC04HM): Service Data of UUID 0x181D, 10 bytes
// (xiaomi-ble's _parse_scale_v1, ESPHome's xiaomi_miscale):
//
//	[0]     control: bit 0 pounds, bit 4 jin (neither = kg), bit 5 stabilized,
//	        bit 7 load removed; bit 1 is set in every real frame (meaning unknown)
//	[1..2]  weight, little endian: kg / 200 (pounds and jin / 100: not decoded)
//	[3..4]  year LE, [5..9] month day hour minute second (the scale's clock, unused)
//
// The scale has no electrodes. The stabilized frame is the final one.
const (
	v1Len      = 10
	v1Pounds   = 0x01
	v1Known02  = 0x02
	v1Jin      = 0x10
	v1Stable   = 0x20
	v1Removed  = 0x80
	v1KnownAll = v1Pounds | v1Known02 | v1Jin | v1Stable | v1Removed
)

func decodeV1(a ble.Advertisement, m []byte) (*device.Reading, error) {
	if len(m) != v1Len || m[0]&^v1KnownAll != 0 || m[0]&(v1Pounds|v1Jin) != 0 {
		return nil, device.ErrUnsupported
	}
	c := m[0]
	r := &device.Reading{
		At: a.At, Protocol: "miscale-181d", Raw: append([]byte(nil), m...),
		Extra: map[string]any{
			"control":    int(c),
			"scale_time": fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02d", u16le(m[3:5]), m[5], m[6], m[7], m[8], m[9]),
		},
	}
	kg := float64(u16le(m[1:3])) / 200
	if c&v1Removed != 0 {
		r.Extra["removed_kg"] = kg
		return r, nil
	}
	r.WeightKg = kg
	r.Final = c&v1Stable != 0 && kg > 0
	return r, nil
}
