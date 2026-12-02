//go:build darwin

package ble

import (
	"context"
	"sync"
	"time"

	"github.com/tinygo-org/cbgo"
)

// On macOS CoreBluetooth is used directly instead of tinygo.org/x/bluetooth:
// that wrapper starts the scan with AllowDuplicates=false, which makes macOS
// coalesce repeated advertisements. A broadcast scale keeps sending the same
// device with changing payload, so every packet has to be delivered.

type delegate struct {
	cbgo.CentralManagerDelegateBase
	h  Handler
	c  *darwinCentral // connections (gatt_darwin.go)
	mu sync.Mutex
	on bool // scan currently running
}

func (d *delegate) DidConnectPeripheral(_ cbgo.CentralManager, prph cbgo.Peripheral) { d.c.didConnect(prph) }

func (d *delegate) DidFailToConnectPeripheral(_ cbgo.CentralManager, prph cbgo.Peripheral, err error) {
	d.c.didFail(prph, err)
}

func (d *delegate) DidDisconnectPeripheral(_ cbgo.CentralManager, prph cbgo.Peripheral, _ error) {
	d.c.didDisconnect(prph)
}

func (d *delegate) CentralManagerDidUpdateState(cm cbgo.CentralManager) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch cm.State() {
	case cbgo.ManagerStatePoweredOn:
		if !d.on {
			cm.Scan(nil, &cbgo.CentralManagerScanOpts{AllowDuplicates: true})
			d.on = true
		}
		d.h.state(StateListening, "")
		return
	case cbgo.ManagerStatePoweredOff:
		d.h.state(StatePoweredOff, "")
	case cbgo.ManagerStateUnauthorized:
		d.h.state(StateUnauthorized, "")
	case cbgo.ManagerStateUnsupported:
		d.h.state(StateUnsupported, "")
	default: // resetting, unknown: wait for the next update
		d.h.state(StateStarting, "")
	}
	d.on = false
}

func (d *delegate) DidDiscoverPeripheral(_ cbgo.CentralManager, prph cbgo.Peripheral, f cbgo.AdvFields, rssi int) {
	a := Advertisement{
		At:               time.Now(),
		Address:          prph.Identifier().String(),
		LocalName:        f.LocalName,
		RSSI:             rssi,
		ManufacturerData: append([]byte(nil), f.ManufacturerData...),
	}
	for _, u := range f.ServiceUUIDs {
		a.ServiceUUIDs = append(a.ServiceUUIDs, u.String())
	}
	for _, sd := range f.ServiceData {
		a.ServiceData = append(a.ServiceData, ServiceData{UUID: sd.UUID.String(), Data: append([]byte(nil), sd.Data...)})
	}
	d.h.adv(a)
}

func run(ctx context.Context, h Handler) {
	h.state(StateStarting, "")
	cm := cbgo.NewCentralManager(nil)
	c := &darwinCentral{cm: cm, links: map[string]*darwinLink{}}
	d := &delegate{h: h, c: c}
	cm.SetDelegate(d)
	setCentral(c)
	<-ctx.Done()
	setCentral(nil)
	c.mu.Lock()
	for _, l := range c.links {
		cm.CancelConnect(l.prph)
	}
	c.mu.Unlock()
	d.mu.Lock()
	if d.on {
		cm.StopScan()
	}
	d.mu.Unlock()
}
