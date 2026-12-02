package qnscale

import (
	"context"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
	"github.com/heptau/zygos/internal/device/gatttest"
)

func mfr(t *testing.T, h string) []byte {
	b, err := hex.DecodeString(h)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMatch(t *testing.T) {
	cases := []struct {
		a     ble.Advertisement
		model string
		fam   family
	}{
		{ble.Advertisement{LocalName: "QN-Scale"}, "QN-Scale (QN)", famQN},
		{ble.Advertisement{LocalName: "Renpho-Scale"}, "Renpho-Scale (QN)", famQN},
		{ble.Advertisement{ManufacturerData: mfr(t, "101a"+"00040003cfe8fc05220d0101")}, "Renpho ES-CS20M (Lefu)", famLefu},
		{ble.Advertisement{LocalName: "ES-CS20M"}, "ES-CS20M (Lefu)", famLefu},
		{ble.Advertisement{ServiceUUIDs: []string{"1A10"}}, "Renpho ES-CS20M (Lefu)", famLefu},
	}
	for _, c := range cases {
		model, ok := Driver{}.Match(c.a)
		if !ok || model != c.model || classify(c.a) != c.fam {
			t.Errorf("%+v: %q %v", c.a, model, ok)
		}
	}
	for _, a := range []ble.Advertisement{{LocalName: "MIBFS"}, {ManufacturerData: mfr(t, "4c001005")}, {}} {
		if _, ok := (Driver{}).Match(a); ok {
			t.Errorf("matched %+v", a)
		}
	}
	if _, err := (Driver{}).Decode(ble.Advertisement{LocalName: "QN-Scale"}); !errors.Is(err, device.ErrUnsupported) {
		t.Error("Decode should refuse")
	}
}

type run struct {
	got  []device.Reading
	err  error
	done chan struct{}
}

func start(t *testing.T, a ble.Advertisement, l *gatttest.Link) *run {
	t.Helper()
	r := &run{done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	go func() {
		defer close(r.done)
		r.err = Driver{}.Measure(ctx, a, device.Session{Link: l, Emit: func(x device.Reading) { r.got = append(r.got, x) },
			Logf: t.Logf})
	}()
	return r
}

// waitFor waits until cond holds (the driver runs in its own goroutine).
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

func TestQNClassicSession(t *testing.T) {
	l := gatttest.New("fff0/fff1", "fff0/fff2")
	r := start(t, ble.Advertisement{LocalName: "QN-Scale"}, l)
	waitFor(t, "subscription", func() bool { return l.Subscribed("fff0", "fff1") })

	// Scale info (from a real ble-scale-sync capture, proto 0xFF, [10] = 03: /100) -> unit kg.
	l.NotifyHex("fff0", "fff1", "1211ff0100000000020a0319000405075b")
	waitFor(t, "config", func() bool { return lastWrite(l) == "1309ff0110000000"+hex.EncodeToString([]byte{sum([]byte{0x13, 0x09, 0xff, 0x01, 0x10})}) })
	// 0x14 -> time command.
	l.Notify("fff0", "fff1", withSum(0x14, 0x04, 0xff))
	waitFor(t, "time", func() bool { w := l.Writes(); return len(w) == 2 && w[1].Data[0] == 0x20 && len(w[1].Data) == 8 })
	// Measurement frames (proto 0x15 example from renpho-escs20m: 72.70 kg, r1 506, r2 494, final).
	l.NotifyHex("fff0", "fff1", "100b151c660000000000"+hex.EncodeToString([]byte{sum(mfr(t, "100b151c660000000000"))}))
	l.NotifyHex("fff0", "fff1", "100b151c660101fa01ee9d")
	<-r.done
	if r.err != nil {
		t.Fatal(r.err)
	}
	if len(r.got) != 2 || r.got[0].Final || !r.got[1].Final || r.got[1].WeightKg != 72.70 ||
		r.got[1].ImpedanceOhm == nil || *r.got[1].ImpedanceOhm != 506 || r.got[1].Extra["r2"] != 494 {
		t.Errorf("%+v", r.got)
	}
	if lastWrite(l) != "1f05151049" {
		t.Errorf("end command %s", lastWrite(l))
	}
}

func TestQNVAProfileAndFrame(t *testing.T) {
	l := gatttest.New("ffe0/ffe1", "ffe0/ffe3", "ffe0/ffe4")
	r := start(t, ble.Advertisement{LocalName: "Renpho-Scale"}, l)
	waitFor(t, "subscription", func() bool { return l.Subscribed("ffe0", "ffe1") })
	l.Notify("ffe0", "ffe1", withSum(0x21, 0x05, 0xff, 0x01)) // extended: wants a profile
	waitFor(t, "profile", func() bool {
		w := l.Writes()
		return len(w) == 1 && w[0].Chr == ble.UUID("ffe3") && w[0].Hex() == "a00d02feffee001e06a40402"+hex.EncodeToString([]byte{w[0].Data[12]})
	})
	l.Notify("ffe0", "ffe1", withSum(0x14, 0x04, 0xff))
	waitFor(t, "time on FFE4", func() bool { w := l.Writes(); return len(w) == 2 && w[1].Chr == ble.UUID("ffe4") })
	// ble-scale-sync es26m capture: 84.80 kg, r1 501, r2 499, scale's fat 24.1 %.
	l.NotifyHex("ffe0", "ffe1", "100eff0102212001f501f300f13c")
	<-r.done
	if r.err != nil || len(r.got) != 1 || r.got[0].WeightKg != 84.80 || *r.got[0].ImpedanceOhm != 501 ||
		r.got[0].Extra["scale_fat_pct"] != 24.1 || r.got[0].Protocol != "qn-va" {
		t.Errorf("%+v %v", r.got, r.err)
	}
}

func TestQNBadFramesAndDisconnect(t *testing.T) {
	l := gatttest.New("fff0/fff1", "fff0/fff2")
	r := start(t, ble.Advertisement{LocalName: "QN-Scale"}, l)
	waitFor(t, "subscription", func() bool { return l.Subscribed("fff0", "fff1") })
	l.NotifyHex("fff0", "fff1", "100b151c660101fa01ee00") // wrong checksum
	l.NotifyHex("fff0", "fff1", "100b15")                 // wrong length
	l.Close()
	<-r.done
	if !errors.Is(r.err, ble.ErrDisconnected) || len(r.got) != 0 {
		t.Errorf("%v %+v", r.err, r.got)
	}
	if err := (Driver{}).Measure(context.Background(), ble.Advertisement{LocalName: "QN-Scale"},
		device.Session{Link: gatttest.New("180a/2a29")}); err == nil {
		t.Error("a link without a QN service was accepted")
	}
}

func TestLefuSession(t *testing.T) {
	l := gatttest.New("1a10/2a10", "1a10/2a11")
	a := ble.Advertisement{LocalName: "ES-CS20M"}
	r := start(t, a, l)
	waitFor(t, "subscription", func() bool { return l.Subscribed("1a10", "2a10") })
	l.NotifyHex("1a10", "2a10", "55aa14000700000036560000a6") // settling, 139.10 kg (ble-scale-sync)
	l.NotifyHex("1a10", "2a10", "55aa14000701000023b903110b") // final, 91.45 kg, 785 Ω (renpho-escs20m)
	<-r.done
	if r.err != nil || len(r.got) != 2 || r.got[0].Final || r.got[0].WeightKg != 139.10 ||
		!r.got[1].Final || r.got[1].WeightKg != 91.45 || *r.got[1].ImpedanceOhm != 785 {
		t.Errorf("%+v %v", r.got, r.err)
	}
	if len(l.Writes()) != 0 {
		t.Errorf("basic Lefu units need no writes: %v", l.Writes())
	}
	if s := (Driver{}).Services(a); len(s) != 1 || s[0] != "1a10" {
		t.Errorf("services %v", s)
	}
}

func TestLefuExtendedAndPowerOff(t *testing.T) {
	l := gatttest.New("1a10/2a10", "1a10/2a11")
	r := start(t, ble.Advertisement{LocalName: "ES-CS20M"}, l)
	waitFor(t, "subscription", func() bool { return l.Subscribed("1a10", "2a10") })
	l.NotifyHex("1a10", "2a10", "55aa18000d01010100001ec301df00ef00ecc3") // 78.75 kg, 479 Ω, fat 23.6 %
	<-r.done
	if r.err != nil || len(r.got) != 1 || r.got[0].WeightKg != 78.75 || *r.got[0].ImpedanceOhm != 479 || r.got[0].Extra["scale_fat_pct"] != 23.6 {
		t.Errorf("%+v %v", r.got, r.err)
	}
	l2 := gatttest.New("1a10/2a10", "1a10/2a11")
	r2 := start(t, ble.Advertisement{LocalName: "ES-CS20M"}, l2)
	waitFor(t, "subscription", func() bool { return l2.Subscribed("1a10", "2a10") })
	off := []byte{0x55, 0xAA, 0x11, 0x00, 0x01, 0x00}
	l2.Notify("1a10", "2a10", append(off, sum(off)))
	<-r2.done
	if r2.err != nil || len(r2.got) != 0 {
		t.Errorf("power off: %v %+v", r2.err, r2.got)
	}
}
