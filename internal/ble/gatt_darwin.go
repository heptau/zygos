//go:build darwin

package ble

import (
	"context"
	"fmt"
	"sync"

	"github.com/tinygo-org/cbgo"
)

// The CentralManager is owned by the scanner (run): CoreBluetooth only lets
// the manager that discovered a peripheral connect to it, so connections go
// through the same one. central is nil while the scanner is not running.
var (
	centralMu sync.Mutex
	central   *darwinCentral
)

type darwinCentral struct {
	cm    cbgo.CentralManager
	mu    sync.Mutex
	links map[string]*darwinLink // by peripheral identifier
}

func setCentral(c *darwinCentral) {
	centralMu.Lock()
	central = c
	centralMu.Unlock()
}

func getCentral() *darwinCentral {
	centralMu.Lock()
	defer centralMu.Unlock()
	return central
}

func (c *darwinCentral) link(id string) *darwinLink {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.links[id]
}

func (c *darwinCentral) didConnect(prph cbgo.Peripheral) {
	if l := c.link(prph.Identifier().String()); l != nil {
		l.signal(l.connected, nil)
	}
}

func (c *darwinCentral) didFail(prph cbgo.Peripheral, err error) {
	if l := c.link(prph.Identifier().String()); l != nil {
		if err == nil {
			err = ErrDisconnected
		}
		l.signal(l.connected, err)
	}
}

func (c *darwinCentral) didDisconnect(prph cbgo.Peripheral) {
	id := prph.Identifier().String()
	if l := c.link(id); l != nil {
		l.gone()
		c.mu.Lock()
		if c.links[id] == l {
			delete(c.links, id)
		}
		c.mu.Unlock()
	}
}

// NewConnector returns the platform's GATT connector. On macOS it works while
// the scanner (Run) is running.
func NewConnector() Connector { return darwinConnector{} }

type darwinConnector struct{}

func (darwinConnector) Connect(ctx context.Context, address string, services []string) (GATT, error) {
	c := getCentral()
	if c == nil || c.cm.State() != cbgo.ManagerStatePoweredOn {
		return nil, ErrNotReady
	}
	id, err := cbgo.ParseUUID(address)
	if err != nil {
		return nil, fmt.Errorf("ble: bad address %q: %w", address, err)
	}
	prphs := c.cm.RetrievePeripheralsWithIdentifiers([]cbgo.UUID{id})
	if len(prphs) == 0 {
		return nil, fmt.Errorf("ble: peripheral %s not known to CoreBluetooth", address)
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultConnectTimeout)
		defer cancel()
	}
	l := &darwinLink{
		c: c, prph: prphs[0], done: make(chan struct{}),
		connected: make(chan error, 1), services: make(chan error, 1), chars: make(chan error, 8),
		byKey: map[string]cbgo.Characteristic{}, subs: map[string]*subscription{},
		notifyState: map[string]chan error{}, reads: map[string]chan readResult{}, writes: map[string]chan error{},
	}
	c.mu.Lock()
	if old := c.links[address]; old != nil {
		c.mu.Unlock()
		return nil, fmt.Errorf("ble: already connected to %s", address)
	}
	c.links[address] = l
	c.mu.Unlock()
	l.prph.SetDelegate(l)
	c.cm.Connect(l.prph, nil)

	fail := func(err error) (GATT, error) {
		l.Close()
		return nil, err
	}
	if err := l.wait(ctx, l.connected); err != nil {
		return fail(err)
	}
	var want []cbgo.UUID
	for _, s := range services {
		u, err := cbgo.ParseUUID(UUID(s))
		if err != nil {
			return fail(fmt.Errorf("ble: bad service UUID %q: %w", s, err))
		}
		want = append(want, u)
	}
	l.prph.DiscoverServices(want)
	if err := l.wait(ctx, l.services); err != nil {
		return fail(err)
	}
	svcs := l.prph.Services()
	for _, s := range svcs {
		l.prph.DiscoverCharacteristics(nil, s)
	}
	for range svcs {
		if err := l.wait(ctx, l.chars); err != nil {
			return fail(err)
		}
	}
	for _, s := range svcs {
		for _, ch := range s.Characteristics() {
			l.byKey[charKey(s.UUID().String(), ch.UUID().String())] = ch
		}
	}
	return l, nil
}

type readResult struct {
	data []byte
	err  error
}

type subscription struct {
	fn     func([]byte)
	values chan []byte
}

// darwinLink is one connection. CoreBluetooth calls the delegate methods on
// its own queue; they only hand results over through channels.
type darwinLink struct {
	cbgo.PeripheralDelegateBase
	c    *darwinCentral
	prph cbgo.Peripheral

	connected, services, chars chan error

	mu          sync.Mutex
	byKey       map[string]cbgo.Characteristic
	subs        map[string]*subscription
	notifyState map[string]chan error
	reads       map[string]chan readResult
	writes      map[string]chan error
	opMu        sync.Mutex // one pending request per characteristic is all the maps hold
	done        chan struct{}
	closeOnce   sync.Once
}

func (l *darwinLink) signal(ch chan error, err error) {
	select {
	case ch <- err:
	default:
	}
}

func (l *darwinLink) gone() {
	l.closeOnce.Do(func() {
		close(l.done)
		l.mu.Lock()
		for _, s := range l.subs {
			close(s.values)
		}
		l.subs = map[string]*subscription{}
		l.mu.Unlock()
	})
}

func (l *darwinLink) wait(ctx context.Context, ch chan error) error {
	select {
	case err := <-ch:
		return err
	case <-l.done:
		return ErrDisconnected
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *darwinLink) Done() <-chan struct{} { return l.done }

func (l *darwinLink) Close() {
	l.c.cm.CancelConnect(l.prph)
	l.c.mu.Lock()
	if id := l.prph.Identifier().String(); l.c.links[id] == l {
		delete(l.c.links, id)
	}
	l.c.mu.Unlock()
	l.gone()
}

func (l *darwinLink) char(svc, chr string) (cbgo.Characteristic, string, error) {
	k := charKey(svc, chr)
	l.mu.Lock()
	defer l.mu.Unlock()
	ch, ok := l.byKey[k]
	if !ok {
		return cbgo.Characteristic{}, k, noChar(svc, chr)
	}
	return ch, k, nil
}

func (l *darwinLink) Has(svc, chr string) bool {
	_, _, err := l.char(svc, chr)
	return err == nil
}

func (l *darwinLink) Subscribe(ctx context.Context, svc, chr string, fn func([]byte)) error {
	ch, k, err := l.char(svc, chr)
	if err != nil {
		return err
	}
	l.opMu.Lock()
	defer l.opMu.Unlock()
	s := &subscription{fn: fn, values: make(chan []byte, 64)}
	res := make(chan error, 1)
	l.mu.Lock()
	l.subs[k] = s
	l.notifyState[k] = res
	l.mu.Unlock()
	go func() {
		for v := range s.values {
			s.fn(v)
		}
	}()
	l.prph.SetNotify(true, ch)
	err = l.wait(ctx, res)
	l.mu.Lock()
	delete(l.notifyState, k)
	l.mu.Unlock()
	return err
}

func (l *darwinLink) Write(ctx context.Context, svc, chr string, data []byte, withResponse bool) error {
	ch, k, err := l.char(svc, chr)
	if err != nil {
		return err
	}
	select {
	case <-l.done:
		return ErrDisconnected
	default:
	}
	if !withResponse {
		l.prph.WriteCharacteristic(data, ch, false)
		return nil
	}
	l.opMu.Lock()
	defer l.opMu.Unlock()
	res := make(chan error, 1)
	l.mu.Lock()
	l.writes[k] = res
	l.mu.Unlock()
	l.prph.WriteCharacteristic(data, ch, true)
	err = l.wait(ctx, res)
	l.mu.Lock()
	delete(l.writes, k)
	l.mu.Unlock()
	return err
}

func (l *darwinLink) Read(ctx context.Context, svc, chr string) ([]byte, error) {
	ch, k, err := l.char(svc, chr)
	if err != nil {
		return nil, err
	}
	l.opMu.Lock()
	defer l.opMu.Unlock()
	res := make(chan readResult, 1)
	l.mu.Lock()
	l.reads[k] = res
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.reads, k)
		l.mu.Unlock()
	}()
	l.prph.ReadCharacteristic(ch)
	select {
	case r := <-res:
		return r.data, r.err
	case <-l.done:
		return nil, ErrDisconnected
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// PeripheralDelegate methods.

func (l *darwinLink) DidDiscoverServices(_ cbgo.Peripheral, err error) { l.signal(l.services, err) }

func (l *darwinLink) DidDiscoverCharacteristics(_ cbgo.Peripheral, _ cbgo.Service, err error) {
	l.signal(l.chars, err)
}

func keyOf(ch cbgo.Characteristic) string {
	return charKey(ch.Service().UUID().String(), ch.UUID().String())
}

func (l *darwinLink) DidUpdateNotificationState(_ cbgo.Peripheral, ch cbgo.Characteristic, err error) {
	l.mu.Lock()
	res := l.notifyState[keyOf(ch)]
	l.mu.Unlock()
	if res != nil {
		l.signal(res, err)
	}
}

func (l *darwinLink) DidWriteValueForCharacteristic(_ cbgo.Peripheral, ch cbgo.Characteristic, err error) {
	l.mu.Lock()
	res := l.writes[keyOf(ch)]
	l.mu.Unlock()
	if res != nil {
		l.signal(res, err)
	}
}

func (l *darwinLink) DidUpdateValueForCharacteristic(_ cbgo.Peripheral, ch cbgo.Characteristic, err error) {
	k := keyOf(ch)
	v := append([]byte(nil), ch.Value()...)
	l.mu.Lock()
	defer l.mu.Unlock()
	if res := l.reads[k]; res != nil {
		select {
		case res <- readResult{v, err}:
		default:
		}
		return
	}
	if s := l.subs[k]; s != nil && err == nil {
		select {
		case s.values <- v:
		default: // the consumer is stuck; dropping is better than blocking CoreBluetooth
		}
	}
}
