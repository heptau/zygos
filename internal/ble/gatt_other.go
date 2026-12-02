//go:build !darwin

package ble

import (
	"context"
	"fmt"
	"sync"

	"tinygo.org/x/bluetooth"
)

// NewConnector returns the platform's GATT connector (tinygo.org/x/bluetooth).
// NOT tried on Linux or Windows yet: Zygos ships for macOS only so far.
func NewConnector() Connector { return tinyConnector{} }

type tinyConnector struct{}

func (tinyConnector) Connect(ctx context.Context, address string, services []string) (GATT, error) {
	mac, err := bluetooth.ParseMAC(address)
	if err != nil {
		return nil, fmt.Errorf("ble: bad address %q: %w", address, err)
	}
	var addr bluetooth.Address
	addr.MAC = mac
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultConnectTimeout)
		defer cancel()
	}
	type result struct {
		dev bluetooth.Device
		err error
	}
	ch := make(chan result, 1)
	go func() {
		d, err := bluetooth.DefaultAdapter.Connect(addr, bluetooth.ConnectionParams{})
		ch <- result{d, err}
	}()
	var dev bluetooth.Device
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		dev = r.dev
	case <-ctx.Done():
		go func() {
			if r := <-ch; r.err == nil {
				_ = r.dev.Disconnect()
			}
		}()
		return nil, ctx.Err()
	}
	var want []bluetooth.UUID
	for _, s := range services {
		u, err := bluetooth.ParseUUID(UUID(s))
		if err != nil {
			_ = dev.Disconnect()
			return nil, fmt.Errorf("ble: bad service UUID %q: %w", s, err)
		}
		want = append(want, u)
	}
	svcs, err := dev.DiscoverServices(want)
	if err != nil {
		_ = dev.Disconnect()
		return nil, err
	}
	l := &tinyLink{dev: dev, chars: map[string]*bluetooth.DeviceCharacteristic{}, done: make(chan struct{})}
	for _, s := range svcs {
		chars, err := s.DiscoverCharacteristics(nil)
		if err != nil {
			_ = dev.Disconnect()
			return nil, err
		}
		for i := range chars {
			c := chars[i]
			l.chars[charKey(s.UUID().String(), c.UUID().String())] = &c
		}
	}
	return l, nil
}

type tinyLink struct {
	dev   bluetooth.Device
	mu    sync.Mutex
	chars map[string]*bluetooth.DeviceCharacteristic
	done  chan struct{}
	once  sync.Once
}

func (l *tinyLink) char(svc, chr string) (*bluetooth.DeviceCharacteristic, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-l.done:
		return nil, ErrDisconnected
	default:
	}
	c, ok := l.chars[charKey(svc, chr)]
	if !ok {
		return nil, noChar(svc, chr)
	}
	return c, nil
}

func (l *tinyLink) Has(svc, chr string) bool {
	_, err := l.char(svc, chr)
	return err == nil
}

func (l *tinyLink) Subscribe(_ context.Context, svc, chr string, fn func([]byte)) error {
	c, err := l.char(svc, chr)
	if err != nil {
		return err
	}
	values := make(chan []byte, 64)
	go func() {
		for {
			select {
			case v := <-values:
				fn(v)
			case <-l.done:
				return
			}
		}
	}()
	return c.EnableNotifications(func(buf []byte) {
		select {
		case values <- append([]byte(nil), buf...):
		default:
		}
	})
}

func (l *tinyLink) Write(_ context.Context, svc, chr string, data []byte, withResponse bool) error {
	c, err := l.char(svc, chr)
	if err != nil {
		return err
	}
	if withResponse {
		_, err = c.Write(data)
	} else {
		_, err = c.WriteWithoutResponse(data)
	}
	return err
}

func (l *tinyLink) Read(_ context.Context, svc, chr string) ([]byte, error) {
	c, err := l.char(svc, chr)
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 512)
	n, err := c.Read(buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

func (l *tinyLink) Done() <-chan struct{} { return l.done }

func (l *tinyLink) Close() {
	l.once.Do(func() {
		close(l.done)
		_ = l.dev.Disconnect()
	})
}
