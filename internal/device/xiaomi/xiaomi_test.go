package xiaomi

import (
	"encoding/hex"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
	"github.com/heptau/zygos/internal/session"
)

var t0 = time.Date(2026, 5, 1, 7, 30, 0, 0, time.UTC)

func adv(t *testing.T, h string, at time.Time) ble.Advertisement {
	t.Helper()
	b, err := hex.DecodeString(h)
	if err != nil {
		t.Fatal(err)
	}
	return ble.Advertisement{At: at, Address: "SCALE", ServiceData: []ble.ServiceData{{UUID: "0000fe95-0000-1000-8000-00805f9b34fb", Data: b}}}
}

func cfg(key, mac string) device.Config { return device.Config{KeyBindkey: key, KeyMAC: mac} }

// Test vectors of the xiaomi-ble library (tests/test_parser.py): service data, MAC, bindkey.
const (
	s200Frame = "4859044c019a80a275939010f0abc4fadc0600003d29c044"
	s200MAC   = "D0:7B:6F:27:D7:29"
	s200Key   = "653b1b10e1cb35e4ac5e60fa45f3bf29"

	s400Packet1 = "4859d53b0abc078ff2348c844138e930220000009e538599"
	s400Packet2 = "4859d53b0bd6ef0b25db72785e7e2f46d6000000d8642df6"
	s400MAC     = "8C:D0:B2:F6:BE:EF"
	s400Key     = "0728974d657a4b60964c1b1677f35f7c"

	proFrame = "4859054b12a3bc6db82994e10dd162d0340000005e55f7e5"
	proMAC   = "D0:7B:6F:F6:BE:EF"
	proKey   = "5b3c8a1e9d2f47c6b0a4e8d1c7f29a63"

	socksFrame = "4859d53b71530438b5894b242c209908da000000479ecda3"
	resetFrame = "4859d53b72036c6794355a19dbc864bfb3000000e4151dc8"
	socksMAC   = "04:AE:47:67:C6:7C"
	socksKey   = "02d2900363ef629c736a4549677acbee"
)

func TestS200(t *testing.T) {
	d := New()
	a := adv(t, s200Frame, t0)
	if model, ok := d.Match(a); !ok || model != "Xiaomi Smart Scale S200" {
		t.Errorf("Match = %q %v", model, ok)
	}
	r, err := d.DecodeWith(a, cfg(s200Key, s200MAC))
	if err != nil {
		t.Fatal(err)
	}
	if r.WeightKg != 62.25 || !r.Final || r.ImpedanceOhm != nil || r.Protocol != "mibeacon-v5" || r.Extra["profile"] != 1 {
		t.Errorf("%+v", r)
	}
}

func TestS400TwoPackets(t *testing.T) {
	d := New()
	c := cfg(s400Key, s400MAC)
	r1, err := d.DecodeWith(adv(t, s400Packet1, t0), c)
	if err != nil {
		t.Fatal(err)
	}
	if r1.WeightKg != 69.9 || r1.Final || r1.HeartRateBPM == nil || *r1.HeartRateBPM != 92 || r1.ImpedanceOhm != nil {
		t.Errorf("packet 1: %+v", r1)
	}
	r2, err := d.DecodeWith(adv(t, s400Packet2, t0.Add(2*time.Second)), c)
	if err != nil {
		t.Fatal(err)
	}
	if r2.WeightKg != 69.9 || !r2.Final || r2.ImpedanceOhm == nil || *r2.ImpedanceOhm != 543 ||
		r2.ImpedanceHighOhm == nil || *r2.ImpedanceHighOhm != 498 || r2.HeartRateBPM == nil || *r2.HeartRateBPM != 92 {
		t.Errorf("packet 2: %+v", r2)
	}
	// The second packet alone (the first was missed, or too long ago) is not a weighing.
	d2 := New()
	if r, _ := d2.DecodeWith(adv(t, s400Packet2, t0), c); r.WeightKg != 0 || r.Final {
		t.Errorf("lone packet 2: %+v", r)
	}
	d.DecodeWith(adv(t, s400Packet1, t0), c)
	if r, _ := d.DecodeWith(adv(t, s400Packet2, t0.Add(time.Minute)), c); r.Final {
		t.Errorf("packet 2 after a minute: %+v", r)
	}
}

func TestS400SocksResetAndPro(t *testing.T) {
	d := New()
	c := cfg(socksKey, socksMAC)
	r, err := d.DecodeWith(adv(t, socksFrame, t0), c)
	if err != nil || r.WeightKg != 74.7 || !r.Final || r.ImpedanceOhm != nil || r.HeartRateBPM != nil {
		t.Errorf("socks: %+v %v", r, err)
	}
	r, err = d.DecodeWith(adv(t, resetFrame, t0), c)
	if err != nil || r.WeightKg != 0 || r.Final {
		t.Errorf("reset: %+v %v", r, err)
	}
	pro := adv(t, proFrame, t0)
	if model, _ := d.Match(pro); model != "Xiaomi Body Composition Scale S400 Pro" {
		t.Errorf("pro model %q", model)
	}
	r, err = d.DecodeWith(pro, cfg(proKey, proMAC))
	if err != nil || r.WeightKg != 0 || r.Final || math.Abs(r.Extra["impedance_raw"].(float64)-498.0) > 1e-9 {
		t.Errorf("pro without its first packet: %+v %v", r, err)
	}
}

func TestNeedsConfig(t *testing.T) {
	d := New()
	a := adv(t, s200Frame, t0)
	for name, c := range map[string]device.Config{
		"nothing":   nil,
		"no MAC":    cfg(s200Key, ""),
		"no key":    cfg("", s200MAC),
		"wrong key": cfg(s400Key, s200MAC),
		"wrong MAC": cfg(s200Key, "11:22:33:44:55:66"),
	} {
		if _, err := d.DecodeWith(a, c); !errors.Is(err, device.ErrNeedsConfig) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := d.Decode(a); !errors.Is(err, device.ErrNeedsConfig) {
		t.Errorf("Decode: %v", err)
	}
	// MAC separators do not matter.
	if r, err := d.DecodeWith(a, cfg(s200Key, "d07b6f27d729")); err != nil || r.WeightKg != 62.25 {
		t.Errorf("bare MAC: %v %v", r, err)
	}
}

func TestRefusesOthers(t *testing.T) {
	d := New()
	for name, h := range map[string]string{
		"toothbrush (unknown product)": "1059277be08d399d4ce000",
		"too short":                    "4859",
	} {
		if _, ok := d.Match(adv(t, h, t0)); ok {
			t.Errorf("%s: matched", name)
		}
	}
	idle := adv(t, "1059044c0129d7276f7bd0", t0) // S200 without an object: at rest
	if _, ok := d.Match(idle); !ok {
		t.Error("idle S200 frame not matched")
	}
	if r, err := d.DecodeWith(idle, nil); err != nil || r.WeightKg != 0 {
		t.Errorf("idle: %+v %v", r, err)
	}
}

func TestTrackerStoresTheS400Weighing(t *testing.T) {
	d := New()
	c := cfg(s400Key, s400MAC)
	var got []session.Weighing
	tr := session.NewTracker(session.Config{}, func(w session.Weighing) { got = append(got, w) })
	at := t0
	for _, f := range []string{s400Packet1, s400Packet1, s400Packet1, s400Packet2, s400Packet2} {
		r, err := d.DecodeWith(adv(t, f, at), c)
		if err != nil {
			t.Fatal(err)
		}
		tr.Feed("s", *r)
		at = at.Add(500 * time.Millisecond)
	}
	tr.Tick(at.Add(time.Minute))
	if len(got) != 1 || got[0].Reading.ImpedanceOhm == nil || *got[0].Reading.ImpedanceOhm != 543 {
		t.Errorf("%+v", got)
	}
}

func TestParseMAC(t *testing.T) {
	for _, s := range []string{"AA:BB:CC:DD:EE:FF", "aa-bb-cc-dd-ee-ff", "aabbccddeeff"} {
		if b, err := ParseMAC(s); err != nil || b[0] != 0xAA || b[5] != 0xFF {
			t.Errorf("%s: %x %v", s, b, err)
		}
	}
	if _, err := ParseMAC("AA:BB"); err == nil {
		t.Error("short MAC accepted")
	}
}
