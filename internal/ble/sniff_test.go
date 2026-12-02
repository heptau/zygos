package ble

import "testing"

func TestSniffFilter(t *testing.T) {
	scale := func(rssi int, payload ...byte) Advertisement {
		return Advertisement{Address: "AA-11", LocalName: "Yoda0", RSSI: rssi, ManufacturerData: payload}
	}
	f := &SniffFilter{}
	if !f.Show(scale(-60, 1, 2), false) {
		t.Fatal("the first packet with data must be shown")
	}
	if f.Show(scale(-60, 1, 2), false) || f.Show(scale(-55, 1, 2), false) {
		t.Error("an identical payload from the same device must not be shown again")
	}
	if !f.Show(scale(-60, 1, 3), false) {
		t.Error("a changed payload must be shown")
	}
	if !f.Show(Advertisement{Address: "BB-22", ManufacturerData: []byte{1, 2}}, false) {
		t.Error("another device with the same payload is a different device")
	}
	if !f.Show(scale(-60, 1, 2), false) {
		t.Error("going back to an earlier payload is a change too")
	}
	// Devices without any data are hidden unless asked for or recognised.
	bare := Advertisement{Address: "CC-33", LocalName: "TV"}
	if f.Show(bare, false) {
		t.Error("a device without data was shown")
	}
	if !f.Show(bare, true) {
		t.Error("a recognised device is always of interest")
	}
	all := &SniffFilter{All: true}
	if !all.Show(Advertisement{Address: "DD-44"}, false) {
		t.Error("--all shows everything")
	}
}

func TestSniffFilterOptions(t *testing.T) {
	a := Advertisement{Address: "6D1F-AB", LocalName: "Chipsea-BLE", RSSI: -62, ManufacturerData: []byte{0xC0, 1}}
	for name, tc := range map[string]struct {
		f    SniffFilter
		want bool
	}{
		"name matches, case-insensitive": {SniffFilter{Name: "chipsea"}, true},
		"name matches the address":       {SniffFilter{Name: "6d1f"}, true},
		"name does not match":            {SniffFilter{Name: "yoda"}, false},
		"strong enough":                  {SniffFilter{MinRSSI: -70}, true},
		"too weak":                       {SniffFilter{MinRSSI: -60}, false},
		"repeat shows identical packets": {SniffFilter{Repeat: true}, true},
	} {
		f := tc.f
		if got := f.Show(a, false); got != tc.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
	rep := &SniffFilter{Repeat: true}
	if !rep.Show(a, false) || !rep.Show(a, false) {
		t.Error("--repeat must show every packet")
	}
}
