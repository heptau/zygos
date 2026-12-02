package beurerold

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
	"github.com/heptau/zygos/internal/device/gatttest"
)

func TestMatch(t *testing.T) {
	for name, sb := range map[string]byte{"BF-700": 0xF7, "BF-800": 0xF7, "RT-Libra-B": 0xF7, "Beurer BF710": 0xE7, "Sanitas SBF70": 0xE7, "SBF75": 0xE7, "AICDSCALE1": 0xE7} {
		if _, ok := (Driver{}).Match(ble.Advertisement{LocalName: name}); !ok {
			t.Errorf("%s not matched", name)
		}
		if got, _ := startByte(name); got != sb {
			t.Errorf("%s start byte %x, want %x", name, got, sb)
		}
	}
	for _, name := range []string{"", "MIBFS", "BF600", "QN-Scale"} {
		if _, ok := (Driver{}).Match(ble.Advertisement{LocalName: name}); ok {
			t.Errorf("matched %q", name)
		}
	}
	if _, err := (Driver{}).Decode(ble.Advertisement{LocalName: "BF-700"}); !errors.Is(err, device.ErrUnsupported) {
		t.Error("Decode should refuse")
	}
}

func TestUID(t *testing.T) {
	if uidValue(uidBytes(0x0102030405060708)) != 0x0102030405060708 {
		t.Error("uid round trip")
	}
}

func TestDecodeRecord(t *testing.T) {
	// ts 0x80000001 (bit 31 masked), 72.50 kg (1450 x 50 g), 512 ohm, fat 23.4 %
	r := decodeRecord([]byte{0x80, 0, 0, 1, 0x05, 0xAA, 0x02, 0x00, 0x00, 0xEA})
	if r == nil || r.WeightKg != 72.5 || r.ImpedanceOhm == nil || *r.ImpedanceOhm != 512 || r.Extra["scale_time"] != int64(1) || r.Extra["scale_fat_pct"] != 23.4 {
		t.Fatalf("%+v", r)
	}
	if decodeRecord([]byte{1, 2, 3}) != nil || decodeRecord([]byte{0, 0, 0, 0, 0, 0, 0, 0}) != nil {
		t.Error("short / zero record accepted")
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func lastWrite(l *gatttest.Link) string {
	w := l.Writes()
	if len(w) == 0 {
		return ""
	}
	return w[len(w)-1].Hex()
}

func run(t *testing.T, name string, l *gatttest.Link) (*[]device.Reading, chan error) {
	got := &[]device.Reading{}
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	go func() {
		done <- Driver{}.Measure(ctx, ble.Advertisement{LocalName: name}, device.Session{Link: l,
			Emit: func(r device.Reading) { *got = append(*got, r) }, Logf: t.Logf})
	}()
	waitFor(t, "subscription", func() bool { return l.Subscribed("ffe0", "ffe1") })
	return got, done
}

func n(l *gatttest.Link, h string) { l.NotifyHex("ffe0", "ffe1", h) }

func TestSessionNewUser(t *testing.T) {
	l := gatttest.New("ffe0/ffe1")
	got, done := run(t, "BF-700", l)
	waitFor(t, "init", func() bool { return lastWrite(l) == "f601" })
	n(l, "f6") // init ack
	waitFor(t, "status", func() bool { return lastWrite(l) == "f7"+"4f"+"0000000000000000" })
	// status ack: unit [7]=2 (lb) -> set kg
	n(l, "f7f04f00"+"5a"+"00"+"00"+"02"+"00000000")
	waitFor(t, "unit", func() bool { return lastWrite(l) == "f74d01" })
	n(l, "f7f04d00")
	waitFor(t, "list", func() bool { return lastWrite(l) == "f733" })
	n(l, "f7f0330000"+"0800") // 0 users, max 8
	// new user uid 100, nick ZYG, 1990-01-01, 170 cm, male activity 3
	waitFor(t, "add", func() bool { return lastWrite(l) == "f731"+"0000000000000064"+"5a5947"+"5a0001aa83" })
	n(l, "f7f03100")
	waitFor(t, "measure", func() bool { return lastWrite(l) == "f740"+"0000000000000064" })
	n(l, "f7f04000")
	n(l, "f7580005aa") // live 72.5 kg, flag 0 (still not final: only the record is)
	n(l, "f759"+"0301"+"0000000000000064")
	n(l, "f759"+"0302"+"00000001"+"05aa")
	n(l, "f759"+"0303"+"0200"+"00ea")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(*got) != 2 || (*got)[0].Final || !(*got)[1].Final || (*got)[1].WeightKg != 72.5 || *(*got)[1].ImpedanceOhm != 512 {
		t.Fatalf("%+v", *got)
	}
	if lastWrite(l) != "f743"+"0000000000000064" {
		t.Errorf("last write %s", lastWrite(l))
	}
}

func TestSessionExistingUser(t *testing.T) {
	l := gatttest.New("ffe0/ffe1")
	got, done := run(t, "Sanitas SBF70", l)
	n(l, "e6")
	waitFor(t, "status", func() bool { return lastWrite(l) == "e74f0000000000000000" })
	n(l, "e7f04f00"+"5a"+"00"+"00"+"01"+"00000000")
	waitFor(t, "list", func() bool { return lastWrite(l) == "e733" })
	n(l, "e7f0330002"+"0800")
	n(l, "e734"+"0201"+"0000000000000063"+"414c49"+"5a") // someone else, uid 99
	n(l, "e734"+"0202"+"0000000000000067"+"5a5947"+"5a") // ours, uid 103
	waitFor(t, "measure", func() bool { return lastWrite(l) == "e740"+"0000000000000067" })
	n(l, "e759"+"0301"+"0000000000000067")
	n(l, "e759"+"0302"+"00000001"+"05aa")
	n(l, "e759"+"0303"+"0200"+"00ea")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(*got) != 1 || !(*got)[0].Final || (*got)[0].WeightKg != 72.5 {
		t.Fatalf("%+v", *got)
	}
}

func TestScaleRefusesNewUser(t *testing.T) {
	l := gatttest.New("ffe0/ffe1")
	_, done := run(t, "BF-800", l)
	n(l, "f6")
	n(l, "f7f04f00"+"5a"+"00"+"00"+"01"+"00000000")
	n(l, "f7f0330000"+"0800")
	waitFor(t, "add", func() bool { return len(lastWrite(l)) > 10 && lastWrite(l)[:4] == "f731" })
	n(l, "f7f03101")
	if err := <-done; err == nil {
		t.Error("expected an error when the scale is full")
	}
}
