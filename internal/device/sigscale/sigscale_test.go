package sigscale

import (
	"context"
	"encoding/hex"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
	"github.com/heptau/zygos/internal/device/gatttest"
)

func init() { pairTimeout = 50 * time.Millisecond }

func h(t *testing.T, s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		a     ble.Advertisement
		model string
	}{
		{ble.Advertisement{LocalName: "BF600"}, "BF600"},
		{ble.Advertisement{LocalName: "Beurer BF 720"}, "Beurer BF 720"},
		{ble.Advertisement{LocalName: "SBF73"}, "SBF73"},
		{ble.Advertisement{ServiceUUIDs: []string{"0000181d-0000-1000-8000-00805f9b34fb"}}, "Bluetooth standard scale"},
		{ble.Advertisement{LocalName: "Scale", ServiceUUIDs: []string{"181B"}}, "Scale"},
	} {
		if model, ok := (Driver{}).Match(c.a); !ok || model != c.model {
			t.Errorf("%+v: %q %v", c.a, model, ok)
		}
	}
	miScale := ble.Advertisement{ServiceUUIDs: []string{"181d"}, ServiceData: []ble.ServiceData{{UUID: "181d", Data: make([]byte, 10)}}}
	for _, a := range []ble.Advertisement{{LocalName: "QN-Scale"}, {LocalName: "MIBFS"}, {}, miScale} {
		if _, ok := (Driver{}).Match(a); ok {
			t.Errorf("matched %+v", a)
		}
	}
}

func TestParseWeight(t *testing.T) {
	r, err := parseWeight(h(t, "0e1c43d00708010e191001f6004e07"), time.Now()) // BF500 frame (ble-scale-sync)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(r.WeightKg-85.90) > 1e-9 || r.At.Year() != 2000 || r.At.Hour() != 14 || r.Extra["scale_user"] != 1 {
		t.Errorf("%+v", r)
	}
	r, _ = parseWeight([]byte{0x01, 0x10, 0x27}, time.Now()) // 100.00 lb
	if math.Abs(r.WeightKg-45.359237) > 1e-6 {
		t.Errorf("pounds: %v", r.WeightKg)
	}
	if _, err := parseWeight([]byte{0x00, 0xff, 0xff}, time.Now()); err == nil {
		t.Error("0xFFFF accepted")
	}
}

func TestParseBody(t *testing.T) {
	b, err := parseBody(h(t, "9803f300962389014042fa2f550f"), time.Now()) // BF788 (ble-scale-sync)
	if err != nil {
		t.Fatal(err)
	}
	if b.fatPct == nil || *b.fatPct != 24.3 || b.impedance == nil || *b.impedance != 393 {
		t.Errorf("%+v", b)
	}
	// Weight field (bit 10) and impedance 0xFFFF (not available).
	b, err = parseBody([]byte{0x00, 0x06, 0xff, 0xff, 0xff, 0xff, 0x1c, 0x43}, time.Now())
	if err != nil || b.impedance != nil || b.fatPct != nil || math.Abs(b.weightKg-85.9) > 1e-9 {
		t.Errorf("%+v %v", b, err)
	}
	if _, err := parseBody([]byte{0x00, 0x10, 0x00, 0x00}, time.Now()); err == nil {
		t.Error("multi-packet accepted")
	}
}

// scale scripts a UDS scale: it registers users, checks consent codes and,
// after "take measurement", sends a weight and a body composition record.
type scale struct {
	l        *gatttest.Link
	nextIdx  byte
	users    map[byte]int
	measured bool
}

func newScale(withBody bool) *scale {
	chars := []string{"181d/2a9d", "181c/2a9f", "181c/2a85", "181c/2a8c", "181c/2a8e", "181c/2a99", "1805/2a2b", "fff0/fff4"}
	if withBody {
		chars = append(chars, "181b/2a9c")
	}
	s := &scale{l: gatttest.New(chars...), nextIdx: 3, users: map[byte]int{}}
	s.l.Values[ble.UUID("181c")+"/"+ble.UUID("2a99")] = []byte{7, 0, 0, 0}
	s.l.OnWrite = func(l *gatttest.Link, w gatttest.Write) {
		switch {
		case w.Chr == ble.UUID("2a9f") && w.Data[0] == 0x01:
			code := int(w.Data[1]) | int(w.Data[2])<<8
			s.users[s.nextIdx] = code
			go l.Notify("181c", "2a9f", []byte{0x20, 0x01, 0x01, s.nextIdx})
		case w.Chr == ble.UUID("2a9f") && w.Data[0] == 0x02:
			res := byte(0x05)
			if code, ok := s.users[w.Data[1]]; ok && code == int(w.Data[2])|int(w.Data[3])<<8 {
				res = 0x01
			}
			go l.Notify("181c", "2a9f", []byte{0x20, 0x02, res})
		case w.Chr == ble.UUID("fff4"):
			s.measured = true
			go func() {
				l.NotifyHex("181d", "2a9d", "0e1c43d00708010e191001f6004e07")
				if withBody {
					l.NotifyHex("181b", "2a9c", "9803f300962389014042fa2f550f")
				}
				time.Sleep(20 * time.Millisecond)
				l.Close() // the scale disconnects when done
			}()
		}
	}
	return s
}

func measure(t *testing.T, s *scale, cfg device.Config) ([]device.Reading, device.Config, error) {
	t.Helper()
	var got []device.Reading
	saved := cfg
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := Driver{}.Measure(ctx, ble.Advertisement{LocalName: "BF600"}, device.Session{
		Link: s.l, Config: cfg, SaveConfig: func(c device.Config) error { saved = c; return nil },
		Emit: func(r device.Reading) { got = append(got, r) }, Logf: t.Logf,
	})
	return got, saved, err
}

func TestFirstConnectionRegistersAndMeasures(t *testing.T) {
	s := newScale(true)
	got, cfg, err := measure(t, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg[KeyUserIndex] != "3" || cfg[KeyConsent] == "" {
		t.Errorf("config %v", cfg)
	}
	if len(got) != 1 || !got[0].Final || math.Abs(got[0].WeightKg-85.90) > 1e-9 || got[0].ImpedanceOhm == nil || *got[0].ImpedanceOhm != 393 {
		t.Errorf("%+v", got)
	}
	var wroteProfile, wroteTime, bumped bool
	for _, w := range s.l.Writes() {
		switch w.Chr {
		case ble.UUID("2a85"):
			wroteProfile = w.Hex() == "c6070101"
		case ble.UUID("2a2b"):
			wroteTime = len(w.Data) == 10
		case ble.UUID("2a99"):
			bumped = w.Hex() == "08000000"
		}
	}
	if !wroteProfile || !wroteTime || !bumped {
		t.Errorf("profile %v time %v db increment %v: %v", wroteProfile, wroteTime, bumped, s.l.Writes())
	}

	// The next connection reuses the slot: no registration, no profile.
	s2 := newScale(false)
	s2.users = s.users
	got, cfg2, err := measure(t, s2, cfg)
	if err != nil || len(got) != 1 || got[0].ImpedanceOhm != nil || cfg2[KeyUserIndex] != "3" {
		t.Errorf("second: %+v %v %v", got, cfg2, err)
	}
	for _, w := range s2.l.Writes() {
		if w.Chr == ble.UUID("2a85") || (w.Chr == ble.UUID("2a9f") && w.Data[0] == 0x01) {
			t.Errorf("registered again: %v", w)
		}
	}
}

func TestForgottenUserIsDropped(t *testing.T) {
	s := newScale(true)
	_, cfg, err := measure(t, s, device.Config{KeyUserIndex: "5", KeyConsent: "1234"})
	if !errors.Is(err, errNotAuthorised) || cfg[KeyUserIndex] != "" {
		t.Errorf("%v %v", err, cfg)
	}
	if s.measured {
		t.Error("asked to measure without consent")
	}
}

func TestPlainWeightScale(t *testing.T) {
	// A scale with only the Weight Scale Service: no UDS, the weight is final at once.
	l := gatttest.New("181d/2a9d")
	done := make(chan []device.Reading)
	go func() {
		var got []device.Reading
		_ = Driver{}.Measure(context.Background(), ble.Advertisement{}, device.Session{Link: l,
			Emit: func(r device.Reading) { got = append(got, r) }})
		done <- got
	}()
	for !l.Subscribed("181d", "2a9d") {
		time.Sleep(time.Millisecond)
	}
	l.Notify("181d", "2a9d", []byte{0x00, 0x1c, 0x43})
	time.Sleep(10 * time.Millisecond)
	l.Close()
	got := <-done
	if len(got) != 1 || math.Abs(got[0].WeightKg-85.9) > 1e-9 || !got[0].Final {
		t.Errorf("%+v", got)
	}
	if err := (Driver{}).Measure(context.Background(), ble.Advertisement{}, device.Session{Link: gatttest.New("180a/2a29")}); err == nil {
		t.Error("a link without the weight characteristic was accepted")
	}
}

func TestCurrentTime(t *testing.T) {
	b := currentTime(time.Date(2026, 12, 6, 7, 8, 9, 0, time.UTC)) // a Sunday
	if hex.EncodeToString(b) != "ea070c06070809070000" {
		t.Errorf("%x", b)
	}
}
