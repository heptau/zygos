package ble

import (
	"testing"
	"time"
)

func TestMonitor(t *testing.T) {
	m := NewMonitor()
	h := m.Handler()
	if s := m.Snapshot(10); s.State != StateStarting || s.LastAdv != 0 || len(s.Devices) != 0 || s.Devices == nil {
		t.Fatalf("initial: %+v", s)
	}
	h.OnState(StateListening, "")
	t0 := time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)
	adv := func(addr string, at time.Time, mfr ...byte) {
		h.OnAdv(Advertisement{At: at, Address: addr, RSSI: -60, LocalName: "x", ManufacturerData: mfr})
	}
	adv("a", t0, 1, 2)
	adv("a", t0.Add(time.Second), 1, 2)   // same payload
	adv("a", t0.Add(2*time.Second), 1, 3) // changed payload
	adv("b", t0.Add(3*time.Second), 9)

	s := m.Snapshot(10)
	if s.State != StateListening || s.LastAdv != t0.Add(3*time.Second).UnixMilli() || len(s.Devices) != 2 {
		t.Fatalf("snapshot: %+v", s)
	}
	if s.Devices[0].Address != "b" { // newest first
		t.Errorf("order: %+v", s.Devices)
	}
	a := s.Devices[1]
	if a.Count != 3 || a.Changed != 1 || a.Mfr != "0103" {
		t.Errorf("device a: %+v", a)
	}
	if got := m.Snapshot(1); len(got.Devices) != 1 {
		t.Errorf("limit: %d", len(got.Devices))
	}
}
