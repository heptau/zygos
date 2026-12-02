// Package ble scans for Bluetooth Low Energy advertisements and hands them,
// platform-independent, to a Handler. Decoding is the business of the device
// drivers, not of this package.
package ble

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// State is the condition of the Bluetooth adapter as seen by the scanner.
type State string

const (
	StateStarting     State = "starting"
	StateListening    State = "listening"
	StatePoweredOff   State = "powered_off"
	StateUnauthorized State = "unauthorized" // missing OS permission
	StateUnsupported  State = "unsupported"
	StateError        State = "error"
)

// ServiceData is one service-data element of an advertisement.
type ServiceData struct {
	UUID string
	Data []byte
}

// Advertisement is one received advertising packet. Address is a MAC address
// on Linux/Windows and a CoreBluetooth UUID on macOS (which hides MACs).
type Advertisement struct {
	At               time.Time
	Address          string
	LocalName        string
	RSSI             int
	ManufacturerData []byte // company id (little endian) followed by payload, as on the air
	ServiceUUIDs     []string
	ServiceData      []ServiceData
}

// Hex renders the advertisement in one line for sniffing and diagnostics.
func (a Advertisement) Hex() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s rssi=%d", a.Address, a.RSSI)
	if a.LocalName != "" {
		fmt.Fprintf(&b, " name=%q", a.LocalName)
	}
	if len(a.ManufacturerData) > 0 {
		fmt.Fprintf(&b, " mfr=%s", hex.EncodeToString(a.ManufacturerData))
	}
	for _, sd := range a.ServiceData {
		fmt.Fprintf(&b, " svc[%s]=%s", sd.UUID, hex.EncodeToString(sd.Data))
	}
	if len(a.ServiceUUIDs) > 0 {
		fmt.Fprintf(&b, " uuids=%s", strings.Join(a.ServiceUUIDs, ","))
	}
	return b.String()
}

// Handler receives scanner output. Both callbacks may be called from
// arbitrary goroutines and must not block.
type Handler struct {
	OnState func(State, string)
	OnAdv   func(Advertisement)
}

func (h Handler) state(s State, detail string) {
	if h.OnState != nil {
		h.OnState(s, detail)
	}
}

func (h Handler) adv(a Advertisement) {
	if h.OnAdv != nil {
		h.OnAdv(a)
	}
}

// Run scans until ctx is cancelled. It never returns an error for an
// unavailable adapter: it reports the state through the handler and keeps
// trying. The implementation is per platform (scanner_*.go).
func Run(ctx context.Context, h Handler) { run(ctx, h) }
