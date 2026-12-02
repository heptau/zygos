package ble

import (
	"encoding/hex"
	"strings"
)

// SniffFilter decides which advertisements `zygos sniff` prints. A scale
// repeats the same frame many times a second, so by default an identical
// payload from the same device is printed once; use Repeat to see every packet.
type SniffFilter struct {
	All     bool   // also devices without manufacturer or service data and unrecognised ones
	Repeat  bool   // print identical consecutive payloads too
	Name    string // only devices whose name or address contains this (case-insensitive)
	MinRSSI int    // only packets at least this strong (e.g. -70); 0 = no limit

	last map[string]string
}

// Show reports whether the advertisement should be printed. recognised says
// that a scale driver knows the frame (these are always of interest).
func (f *SniffFilter) Show(a Advertisement, recognised bool) bool {
	if f.Name != "" {
		needle := strings.ToLower(f.Name)
		if !strings.Contains(strings.ToLower(a.LocalName), needle) && !strings.Contains(strings.ToLower(a.Address), needle) {
			return false
		}
	}
	if f.MinRSSI != 0 && a.RSSI < f.MinRSSI {
		return false
	}
	if !f.All && !recognised && len(a.ManufacturerData) == 0 && len(a.ServiceData) == 0 {
		return false
	}
	if f.Repeat {
		return true
	}
	payload := hex.EncodeToString(a.ManufacturerData)
	for _, sd := range a.ServiceData {
		payload += "|" + sd.UUID + ":" + hex.EncodeToString(sd.Data)
	}
	if f.last == nil {
		f.last = map[string]string{}
	}
	if prev, seen := f.last[a.Address]; seen && prev == payload {
		return false
	}
	f.last[a.Address] = payload
	return true
}
