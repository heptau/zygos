// Package gatttest is a scripted stand-in for a GATT connection, for testing
// the drivers of connectable scales without a scale: the test lists the
// characteristics, sees every write and answers with notifications.
package gatttest

import (
	"context"
	"encoding/hex"
	"fmt"
	"sync"

	"github.com/heptau/zygos/internal/ble"
)

// Write is one write the driver made.
type Write struct {
	Svc, Chr string // canonical UUIDs
	Data     []byte
}

// Hex renders the written bytes.
func (w Write) Hex() string { return hex.EncodeToString(w.Data) }

// Link is a fake ble.GATT.
type Link struct {
	// OnWrite, when set, is called after every write (outside the lock): the
	// scripted scale answers through Notify.
	OnWrite func(l *Link, w Write)
	// Values answer Read by "svc/chr" key (canonical UUIDs).
	Values map[string][]byte

	mu     sync.Mutex
	chars  map[string]bool
	subs   map[string]func([]byte)
	writes []Write
	done   chan struct{}
	once   sync.Once
}

// New creates a link offering the given characteristics, as "svc/chr" pairs
// in any UUID form ("fff0/fff1").
func New(chars ...string) *Link {
	l := &Link{chars: map[string]bool{}, subs: map[string]func([]byte){}, done: make(chan struct{}), Values: map[string][]byte{}}
	for _, c := range chars {
		svc, chr := split(c)
		l.chars[key(svc, chr)] = true
	}
	return l
}

func split(c string) (string, string) {
	for i := range c {
		if c[i] == '/' {
			return c[:i], c[i+1:]
		}
	}
	panic("gatttest: characteristic must be svc/chr: " + c)
}

func key(svc, chr string) string { return ble.UUID(svc) + "/" + ble.UUID(chr) }

// Has implements ble.GATT.
func (l *Link) Has(svc, chr string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.chars[key(svc, chr)]
}

func (l *Link) check(svc, chr string) error {
	select {
	case <-l.done:
		return ble.ErrDisconnected
	default:
	}
	if !l.Has(svc, chr) {
		return fmt.Errorf("%w: %s", ble.ErrNoCharacteristic, key(svc, chr))
	}
	return nil
}

// Subscribe implements ble.GATT. Notifications are delivered synchronously by Notify.
func (l *Link) Subscribe(_ context.Context, svc, chr string, fn func([]byte)) error {
	if err := l.check(svc, chr); err != nil {
		return err
	}
	l.mu.Lock()
	l.subs[key(svc, chr)] = fn
	l.mu.Unlock()
	return nil
}

// Subscribed reports whether the driver subscribed to the characteristic.
func (l *Link) Subscribed(svc, chr string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.subs[key(svc, chr)] != nil
}

// Write implements ble.GATT.
func (l *Link) Write(_ context.Context, svc, chr string, data []byte, _ bool) error {
	if err := l.check(svc, chr); err != nil {
		return err
	}
	w := Write{Svc: ble.UUID(svc), Chr: ble.UUID(chr), Data: append([]byte(nil), data...)}
	l.mu.Lock()
	l.writes = append(l.writes, w)
	l.mu.Unlock()
	if l.OnWrite != nil {
		l.OnWrite(l, w)
	}
	return nil
}

// Read implements ble.GATT.
func (l *Link) Read(_ context.Context, svc, chr string) ([]byte, error) {
	if err := l.check(svc, chr); err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]byte(nil), l.Values[key(svc, chr)]...), nil
}

// Done implements ble.GATT.
func (l *Link) Done() <-chan struct{} { return l.done }

// Close implements ble.GATT (and is how a test simulates a disconnect).
func (l *Link) Close() { l.once.Do(func() { close(l.done) }) }

// Notify delivers a value to the driver's subscription; false when there is none.
func (l *Link) Notify(svc, chr string, data []byte) bool {
	l.mu.Lock()
	fn := l.subs[key(svc, chr)]
	l.mu.Unlock()
	if fn == nil {
		return false
	}
	fn(append([]byte(nil), data...))
	return true
}

// NotifyHex is Notify with a hex string.
func (l *Link) NotifyHex(svc, chr, h string) bool {
	b, err := hex.DecodeString(h)
	if err != nil {
		panic(err)
	}
	return l.Notify(svc, chr, b)
}

// Writes returns the writes so far.
func (l *Link) Writes() []Write {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Write(nil), l.writes...)
}
