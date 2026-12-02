package miscale

import (
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
	"github.com/heptau/zygos/internal/session"
)

const uuidFull = "0000181b-0000-1000-8000-00805f9b34fb"

func frame(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func adv(uuid string, data []byte, name string) ble.Advertisement {
	return ble.Advertisement{
		At: time.Date(2026, 5, 1, 7, 30, 0, 0, time.UTC), Address: "AAAA", LocalName: name,
		ServiceData: []ble.ServiceData{{UUID: uuid, Data: data}},
	}
}

// Frames published by others (no capture of the owner's yet).
var published = []struct {
	name   string
	hex    string
	kg     float64
	final  bool
	imp    int // 0 = none
	source string
}{
	{"75.00 kg stabilized, no impedance", "02 24 b2 07 01 04 03 06 37 fd ff 98 3a", 75.00, false, 0, "ipanalytics README"},
	{"74.25 kg with impedance 444", "02 26 ea 07 0b 10 17 34 27 bc 01 02 3a", 74.25, true, 444, "ble-scale-sync issue #134"},
	{"85.15 kg with impedance 428", "02 26 b2 07 05 04 0f 02 01 ac 01 86 42", 85.15, true, 428, "xiaomi-ble tests"},
}

// Mi Smart Scale (0x181D) frames from xiaomi-ble's tests.
func TestDecodeV1(t *testing.T) {
	cases := []struct {
		name    string
		hex     string
		kg      float64
		final   bool
		removed bool
	}{
		{"86.55 kg stabilized", "22 9e 43 e5 07 04 0b 10 13 01", 86.55, true, false},
		{"87.2 kg, load removed", "a2 20 44 b2 07 01 01 0a 1a 15", 0, false, true},
		{"0.1 kg with the load-removed bit", "82 14 00 e5 07 04 0b 10 17 08", 0, false, true},
		{"0 kg, reset", "80 00 00 e5 07 04 0b 10 13 01", 0, false, true},
	}
	for _, c := range cases {
		a := adv("0000181d-0000-1000-8000-00805f9b34fb", frame(t, c.hex), "MI SCALE2")
		model, ok := Driver{}.Match(a)
		if !ok || model != "Mi Smart Scale (MI SCALE2)" {
			t.Errorf("%s: Match = %q %v", c.name, model, ok)
		}
		r, err := Driver{}.Decode(a)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		_, removed := r.Extra["removed_kg"]
		if math.Abs(r.WeightKg-c.kg) > 1e-9 || r.Final != c.final || removed != c.removed || r.Protocol != "miscale-181d" || r.ImpedanceOhm != nil {
			t.Errorf("%s: %v kg final=%v removed=%v %s", c.name, r.WeightKg, r.Final, removed, r.Protocol)
		}
	}
	if r, _ := (Driver{}).Decode(adv("181d", frame(t, "22 9e 43 e5 07 04 0b 10 13 01"), "")); r.Extra["scale_time"] != "2021-04-11T16:19:01" {
		t.Errorf("scale_time %v", r.Extra["scale_time"])
	}
	for name, h := range map[string]string{
		"pounds": "23 9e 43 e5 07 04 0b 10 13 01", "jin": "32 9e 43 e5 07 04 0b 10 13 01",
		"unknown bit": "26 9e 43 e5 07 04 0b 10 13 01", "short": "22 9e 43 e5 07 04 0b 10 13",
	} {
		if _, ok := (Driver{}).Match(adv("181d", frame(t, h), "")); ok {
			t.Errorf("%s: matched", name)
		}
	}
}

func TestDecodePublishedFrames(t *testing.T) {
	for _, c := range published {
		a := adv(uuidFull, frame(t, c.hex), "MIBFS")
		model, ok := Driver{}.Match(a)
		if !ok || model != "Mi Body Composition Scale 2 (MIBFS)" {
			t.Errorf("%s: Match = %q %v", c.name, model, ok)
			continue
		}
		r, err := Driver{}.Decode(a)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if math.Abs(r.WeightKg-c.kg) > 1e-9 || r.Final != c.final || r.Protocol != "miscale-181b" || !r.At.Equal(a.At) {
			t.Errorf("%s (%s): got %v kg final=%v protocol=%s", c.name, c.source, r.WeightKg, r.Final, r.Protocol)
		}
		switch {
		case c.imp == 0 && r.ImpedanceOhm != nil:
			t.Errorf("%s: impedance %d, want none", c.name, *r.ImpedanceOhm)
		case c.imp != 0 && (r.ImpedanceOhm == nil || *r.ImpedanceOhm != c.imp):
			t.Errorf("%s: impedance %v, want %d", c.name, r.ImpedanceOhm, c.imp)
		}
		if r.ImpedanceHighOhm != nil || r.HeartRateBPM != nil {
			t.Errorf("%s: values the scale does not send", c.name)
		}
	}
	r, _ := Driver{}.Decode(adv(uuidFull, frame(t, published[1].hex), ""))
	if r.Extra["scale_time"] != "2026-11-16T23:52:39" || r.Extra["flags"] != 0x26 || r.Extra["impedance_raw"] != 444 {
		t.Errorf("extras: %v", r.Extra)
	}
}

// build makes a kg frame with the given flags, impedance and weight in kg.
func build(flags byte, imp int, kg float64) []byte {
	w := int(math.Round(kg * 200))
	return []byte{0x02, flags, 0xb2, 0x07, 1, 1, 0, 0, 0, byte(imp), byte(imp >> 8), byte(w), byte(w >> 8)}
}

func TestWeighingSequence(t *testing.T) {
	cases := []struct {
		name    string
		m       []byte
		kg      float64
		final   bool
		hasImp  bool
		removed bool
	}{
		{"moving", build(0x04, 0xfffd, 68.4), 68.4, false, false, false},
		{"stabilized, waiting for impedance", build(0x24, 0xfffd, 70.1), 70.1, false, false, false},
		{"stabilized with impedance", build(0x26, 512, 70.1), 70.1, true, true, false},
		{"impedance flag with the absent marker", build(0x26, 0xfffd, 70.1), 70.1, true, false, false},
		{"impedance out of range", build(0x26, 3000, 70.1), 70.1, true, false, false},
		{"impedance zero", build(0x26, 0, 70.1), 70.1, true, false, false},
		{"load removed: nobody on the scale", build(0xa6, 512, 70.1), 0, false, false, true},
	}
	for _, c := range cases {
		r, err := Driver{}.Decode(adv("181B", c.m, ""))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if math.Abs(r.WeightKg-c.kg) > 1e-9 || r.Final != c.final || (r.ImpedanceOhm != nil) != c.hasImp {
			t.Errorf("%s: %v kg final=%v impedance=%v", c.name, r.WeightKg, r.Final, r.ImpedanceOhm)
		}
		if _, ok := r.Extra["removed_kg"]; ok != c.removed {
			t.Errorf("%s: removed_kg present=%v", c.name, ok)
		}
	}
}

func TestRefusesWhatItCannotDecode(t *testing.T) {
	ok := build(0x26, 512, 70.1)
	mut := func(f func([]byte)) []byte {
		m := append([]byte(nil), ok...)
		f(m)
		return m
	}
	cases := map[string]ble.Advertisement{
		"pounds":                          adv(uuidFull, mut(func(m []byte) { m[0] = 0x03 }), ""),
		"unknown control byte":            adv(uuidFull, mut(func(m []byte) { m[0] = 0x12 }), ""),
		"flag 0x40 (date invalid/catty?)": adv(uuidFull, mut(func(m []byte) { m[1] |= 0x40 }), ""),
		"flag 0x01":                       adv(uuidFull, mut(func(m []byte) { m[1] |= 0x01 }), ""),
		"one byte short":                  adv(uuidFull, ok[:12], ""),
		"one byte long":                   adv(uuidFull, append(append([]byte(nil), ok...), 0), ""),
		"older Mi Scale service 181D":     adv("0000181d-0000-1000-8000-00805f9b34fb", ok, ""),
		"Xiaomi MiBeacon (fe95)":          adv("0000fe95-0000-1000-8000-00805f9b34fb", ok, ""),
		"no service data":                 {ManufacturerData: []byte{0x4c, 0x00, 0x10, 0x05}},
	}
	for name, a := range cases {
		if _, ok := (Driver{}).Match(a); ok {
			t.Errorf("%s: matched", name)
		}
		if _, err := (Driver{}).Decode(a); !errors.Is(err, device.ErrUnsupported) {
			t.Errorf("%s: Decode error = %v, want ErrUnsupported", name, err)
		}
	}
}

func TestUUIDFormsAndRawCopy(t *testing.T) {
	for _, u := range []string{"181b", "181B", "0x181B", strings.ToUpper(uuidFull)} {
		if _, ok := (Driver{}).Match(adv(u, build(0x24, 0xfffd, 70), "")); !ok {
			t.Errorf("UUID %q not recognised", u)
		}
	}
	m := build(0x26, 512, 70.1)
	r, _ := Driver{}.Decode(adv("181b", m, ""))
	m[11] = 0xff
	if r.Raw[11] == 0xff {
		t.Error("Raw aliases the advertisement buffer")
	}
	if model, _ := (Driver{}).Match(adv("181b", build(0x24, 0xfffd, 70), "")); model != "Mi Body Composition Scale 2" {
		t.Errorf("model without a name: %q", model)
	}
	if (Driver{}).ID() != "miscale" {
		t.Error("ID")
	}
}

// The frames of one weighing, fed to the real weighing tracker: barefoot the impedance frame is stored, in shoes
// (no impedance ever) the steady weight is stored once the person steps off.
func TestTrackerStoresOneWeighing(t *testing.T) {
	t0 := time.Date(2026, 5, 1, 7, 30, 0, 0, time.UTC)
	run := func(frames [][]byte) []session.Weighing {
		var got []session.Weighing
		tr := session.NewTracker(session.Config{}, func(w session.Weighing) { got = append(got, w) })
		at := t0
		for _, m := range frames {
			a := adv("181b", m, "")
			a.At = at
			r, err := Driver{}.Decode(a)
			if err != nil {
				t.Fatal(err)
			}
			tr.Feed("s", *r)
			at = at.Add(300 * time.Millisecond)
		}
		tr.Tick(at.Add(10 * time.Second))
		return got
	}
	moving := [][]byte{build(0x04, 0xfffd, 30), build(0x04, 0xfffd, 69.8), build(0x04, 0xfffd, 70.1)}
	stable := [][]byte{build(0x24, 0xfffd, 70.1), build(0x24, 0xfffd, 70.1), build(0x24, 0xfffd, 70.1)}
	removed := [][]byte{build(0xa6, 512, 70.1), build(0xa6, 512, 70.1)}

	barefoot := append(append(append([][]byte{}, moving...), stable...), build(0x26, 512, 70.1), build(0x26, 512, 70.1))
	got := run(append(barefoot, removed...))
	if len(got) != 1 || got[0].Reading.ImpedanceOhm == nil || *got[0].Reading.ImpedanceOhm != 512 || got[0].Reading.WeightKg != 70.1 {
		t.Errorf("barefoot: %+v", got)
	}

	shoes := append(append(append([][]byte{}, moving...), stable...), build(0xa4, 0xfffd, 70.1), build(0xa4, 0xfffd, 70.1))
	got = run(shoes)
	if len(got) != 1 || got[0].Reading.ImpedanceOhm != nil || got[0].Reading.WeightKg != 70.1 {
		t.Errorf("in shoes: %+v", got)
	}
}
