package okok

import (
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
)

func frame(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func adv(m []byte, name string) ble.Advertisement {
	return ble.Advertisement{At: time.Date(2026, 5, 1, 7, 30, 0, 0, time.UTC), Address: "AAAA", LocalName: name, ManufacturerData: m}
}

// Frames of the "C0" family as captured from real scales and published in openScale issue #1177 (Yoda0) and in the
// BodyScale project's README; the scale's own address bytes (9..14) are zeroed here, they are not decoded.
var realC0 = []struct {
	name   string
	hex    string
	kg     float64
	final  bool
	source string
}{
	{"76.3 kg", "C0 3F 1D CE 13 88 00 00 25 00 00 00 00 00 00", 76.30, true, "openScale #1177"},
	{"82.7 kg", "C0 40 20 4E 13 88 00 00 25 00 00 00 00 00 00", 82.70, true, "openScale #1177"},
	{"88.2 kg", "C0 41 22 74 13 88 00 00 25 00 00 00 00 00 00", 88.20, true, "openScale #1177"},
	{"87.75 kg", "C0 82 22 47 13 88 00 00 25 00 00 00 00 00 00", 87.75, true, "openScale #1177"},
	{"idle frame, 0.00 kg", "C0 3F 00 00 00 00 00 00 24 00 00 00 00 00 00", 0, false, "openScale #1177"},
	{"idle frame, counter 41", "C0 41 00 00 00 00 00 00 24 00 00 00 00 00 00", 0, false, "openScale #1177"},
	{"58.4 kg with product bytes", "C0 35 16 D0 17 70 0A 01 25 00 00 00 00 00 00", 58.40, true, "BodyScale README"},
	// The owner's scale (2026-12-02, three weighings, display 76.85 kg every time). Bytes 4-5 are 0 in the first
	// frames after the scale wakes up and 6000 otherwise; bytes 6-7 stayed 0A 11 while the display showed 17 and
	// then 19 °C, so they are not the temperature.
	{"owner: 76.85 kg final", "C0 11 1E 05 17 70 0A 11 25 00 00 00 00 00 00", 76.85, true, "owner's scale"},
	{"owner: 76.85 kg still moving", "C0 B2 1E 05 17 70 0A 11 24 00 00 00 00 00 00", 76.85, false, "owner's scale"},
	{"owner: 76.55 kg just after waking", "C0 08 1D E7 00 00 0A 11 24 00 00 00 00 00 00", 76.55, false, "owner's scale"},
	{"owner: 16.90 kg stepping off", "C0 12 06 9A 17 70 0A 11 24 00 00 00 00 00 00", 16.90, false, "owner's scale"},
	{"owner: 77.30 kg final, in shoes", "C0 16 1E 32 17 70 0A 11 25 00 00 00 00 00 00", 77.30, true, "owner's scale"},
	{"owner: idle frame", "C0 69 00 00 17 70 0A 11 24 00 00 00 00 00 00", 0, false, "owner's scale"},
}

func TestDecodeRealC0Frames(t *testing.T) {
	for _, c := range realC0 {
		a := adv(frame(t, c.hex), "Yoda0")
		model, ok := Driver{}.Match(a)
		if !ok || !strings.Contains(model, "OKOK C0") || !strings.Contains(model, "Yoda0") {
			t.Errorf("%s: Match = %q %v", c.name, model, ok)
			continue
		}
		r, err := Driver{}.Decode(a)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if math.Abs(r.WeightKg-c.kg) > 1e-9 || r.Final != c.final || r.Protocol != "okok-c0" || !r.At.Equal(a.At) {
			t.Errorf("%s (%s): got %v kg final=%v protocol=%s", c.name, c.source, r.WeightKg, r.Final, r.Protocol)
		}
		if r.ImpedanceOhm != nil || r.ImpedanceHighOhm != nil || r.HeartRateBPM != nil {
			t.Errorf("%s: the constant in bytes 4-5 must not be reported as impedance", c.name)
		}
	}
	r, _ := Driver{}.Decode(adv(frame(t, realC0[0].hex), ""))
	if r.Extra["counter"] != 0x3F || r.Extra["r1_raw"] != 0x1388 || r.Extra["properties"] != 0x25 {
		t.Errorf("extras: %v", r.Extra)
	}
}

// V20 has no published capture with a known weight: these frames are built from the documented layout
// (properties, big-endian weight, XOR checksum seeded with 0x20), so they test the code, not the scale.
func buildV20(props byte, counter byte, raw int, mutate func([]byte)) []byte {
	m := make([]byte, lenV20)
	m[0], m[1] = 0xCA, 0x20
	p := m[2:]
	p[6], p[7], p[8], p[9] = props, counter, byte(raw>>8), byte(raw)
	p[10], p[11] = 0x02, 0x58
	x := byte(0x20)
	for _, b := range p[:12] {
		x ^= b
	}
	p[12] = x
	if mutate != nil {
		mutate(m)
	}
	return m
}

func TestDecodeV20(t *testing.T) {
	cases := []struct {
		name  string
		m     []byte
		kg    float64
		final bool
	}{
		{"final, tenths", buildV20(0x01, 7, 705, nil), 70.5, true},
		{"final, hundredths", buildV20(0x05, 8, 7050, nil), 70.50, true},
		{"moving, hundredths", buildV20(0x04, 9, 6931, nil), 69.31, false},
	}
	for _, c := range cases {
		a := adv(c.m, "ADV")
		if model, ok := (Driver{}).Match(a); !ok || !strings.Contains(model, "V20") {
			t.Errorf("%s: Match = %q %v", c.name, model, ok)
		}
		r, err := Driver{}.Decode(a)
		if err != nil || math.Abs(r.WeightKg-c.kg) > 1e-9 || r.Final != c.final || r.Protocol != "okok-v20" {
			t.Errorf("%s: %+v %v", c.name, r, err)
		}
	}
	// A corrupted frame fails the checksum and is not matched at all.
	bad := buildV20(0x05, 8, 7050, func(m []byte) { m[10] ^= 0x01 })
	if _, ok := (Driver{}).Match(adv(bad, "")); ok {
		t.Error("a frame with a wrong checksum was matched")
	}
	if _, err := (Driver{}).Decode(adv(bad, "")); !errors.Is(err, device.ErrUnsupported) {
		t.Errorf("checksum failure: %v", err)
	}
}

func TestRefusesWhatItCannotDecode(t *testing.T) {
	c0 := func(mutate func([]byte)) []byte {
		m := frame(t, realC0[0].hex)
		mutate(m)
		return m
	}
	cases := map[string][]byte{
		"C0 with an unknown properties value": c0(func(m []byte) { m[8] = 0x22 }),
		"C0 with pounds/other unit bits":      c0(func(m []byte) { m[8] = 0x2D }),
		"C0 without the 001 pattern":          c0(func(m []byte) { m[8] = 0x45 }),
		"C0 one byte short":                   frame(t, realC0[0].hex)[:14],
		"C0 one byte long":                    append(frame(t, realC0[0].hex), 0),
		"another lead byte":                   c0(func(m []byte) { m[0] = 0xC1 }),
		"V20 with unknown properties":         buildV20(0x03, 1, 700, nil),
		"V11 dialect (not decoded)":           append([]byte{0xCA, 0x11}, make([]byte, 23)...),
		"0xF0FF dialect (not decoded)":        {0xFF, 0xF0, 0x01, 0x02, 0x03, 0x04},
		"an Apple advertisement":              frame(t, "4C 00 10 05 01 18 5A 2E 3B"),
		"nothing":                             nil,
	}
	for name, m := range cases {
		a := adv(m, "")
		if _, ok := (Driver{}).Match(a); ok {
			t.Errorf("%s: matched", name)
		}
		if _, err := (Driver{}).Decode(a); !errors.Is(err, device.ErrUnsupported) {
			t.Errorf("%s: Decode error = %v, want ErrUnsupported", name, err)
		}
	}
}

func TestRawIsACopyAndModelNames(t *testing.T) {
	m := frame(t, realC0[0].hex)
	r, _ := Driver{}.Decode(adv(m, ""))
	m[2] = 0xFF
	if r.Raw[2] != 0x1D {
		t.Error("Raw aliases the advertisement buffer")
	}
	if model, _ := (Driver{}).Match(adv(frame(t, realC0[0].hex), "")); model != "OKOK C0" {
		t.Errorf("model without a name: %q", model)
	}
	if (Driver{}).ID() != "okok" {
		t.Error("ID")
	}
}

func TestRegistryFindsTheDriver(t *testing.T) {
	reg := device.NewRegistry(Driver{})
	d, model, ok := reg.Identify(adv(frame(t, realC0[0].hex), "Chipsea-BLE"))
	if !ok || d.ID() != "okok" || !strings.Contains(model, "Chipsea-BLE") {
		t.Errorf("%v %q %v", d, model, ok)
	}
	if _, _, ok := reg.Identify(adv(frame(t, "4C 00 10 05"), "")); ok {
		t.Error("identified a phone as a scale")
	}
	if len(reg.Drivers()) != 1 {
		t.Error("Drivers")
	}
}

func TestPlausibleWeight(t *testing.T) {
	for kg, want := range map[float64]bool{0: false, 1.9: false, 2: true, 70: true, 300: true, 300.1: false, 655.35: false} {
		if PlausibleWeight(kg) != want {
			t.Errorf("PlausibleWeight(%v) != %v", kg, want)
		}
	}
}
