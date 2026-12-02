package ble

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// GATT is an open connection to a peripheral whose services were discovered.
// Scales that do not broadcast their measurements (Renpho, Beurer, ...) are
// read through it. All methods are safe for concurrent use; every call fails
// with ErrDisconnected once the link is gone.
type GATT interface {
	// Has reports whether the peripheral offers the characteristic.
	Has(svc, chr string) bool
	// Subscribe enables notifications or indications (whichever the
	// characteristic supports) and calls fn with every value, in order, from a
	// single goroutine. fn must not block for long.
	Subscribe(ctx context.Context, svc, chr string, fn func([]byte)) error
	// Write writes a value, with or without a response.
	Write(ctx context.Context, svc, chr string, data []byte, withResponse bool) error
	// Read reads a value.
	Read(ctx context.Context, svc, chr string) ([]byte, error)
	// Done is closed when the peripheral disconnects or Close is called.
	Done() <-chan struct{}
	// Close disconnects.
	Close()
}

// Connector opens GATT connections to peripherals seen by the scanner.
type Connector interface {
	// Connect connects to the peripheral with the scanner's address and
	// discovers the given services (full or 16-bit UUIDs) with all their
	// characteristics. The context bounds only the connection setup.
	Connect(ctx context.Context, address string, services []string) (GATT, error)
}

var (
	// ErrDisconnected: the peripheral went away.
	ErrDisconnected = errors.New("ble: disconnected")
	// ErrNoCharacteristic: the peripheral does not offer the characteristic.
	ErrNoCharacteristic = errors.New("ble: no such characteristic")
	// ErrNotReady: Bluetooth is not running (off, not authorised, scanner stopped).
	ErrNotReady = errors.New("ble: bluetooth not ready")
)

// DefaultConnectTimeout bounds a connection attempt when the caller's context has no deadline.
const DefaultConnectTimeout = 15 * time.Second

const baseUUIDSuffix = "-0000-1000-8000-00805f9b34fb"

// UUID returns the canonical form of a UUID: lower-case, 128-bit with dashes.
// "181B", "0x181b", "0000181b" and the full form all give
// "0000181b-0000-1000-8000-00805f9b34fb".
func UUID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "0x")
	switch len(s) {
	case 4:
		return "0000" + s + baseUUIDSuffix
	case 8:
		return s + baseUUIDSuffix
	case 32:
		return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
	}
	return s
}

// SameUUID compares two UUIDs in any of the forms UUID accepts.
func SameUUID(a, b string) bool { return UUID(a) == UUID(b) }

// HasService reports whether the advertisement lists the service UUID.
func (a Advertisement) HasService(uuid string) bool {
	for _, u := range a.ServiceUUIDs {
		if SameUUID(u, uuid) {
			return true
		}
	}
	return false
}

// ServiceDataFor returns the service data of the given UUID, or nil.
func (a Advertisement) ServiceDataFor(uuid string) []byte {
	for _, sd := range a.ServiceData {
		if SameUUID(sd.UUID, uuid) {
			return sd.Data
		}
	}
	return nil
}

func charKey(svc, chr string) string { return UUID(svc) + "/" + UUID(chr) }

func noChar(svc, chr string) error {
	return fmt.Errorf("%w: %s/%s", ErrNoCharacteristic, UUID(svc), UUID(chr))
}
