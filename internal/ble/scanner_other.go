//go:build !darwin

package ble

import (
	"context"
	"time"

	"tinygo.org/x/bluetooth"
)

func run(ctx context.Context, h Handler) {
	backoff := time.Second
	for ctx.Err() == nil {
		h.state(StateStarting, "")
		ad := bluetooth.DefaultAdapter
		if err := ad.Enable(); err != nil {
			h.state(StatePoweredOff, err.Error())
		} else {
			h.state(StateListening, "")
			go func() { <-ctx.Done(); _ = ad.StopScan() }()
			err := ad.Scan(func(_ *bluetooth.Adapter, r bluetooth.ScanResult) {
				a := Advertisement{
					At:        time.Now(),
					Address:   r.Address.String(),
					LocalName: r.LocalName(),
					RSSI:      int(r.RSSI),
				}
				for _, m := range r.ManufacturerData() {
					a.ManufacturerData = append(a.ManufacturerData, byte(m.CompanyID), byte(m.CompanyID>>8))
					a.ManufacturerData = append(a.ManufacturerData, m.Data...)
				}
				for _, u := range r.ServiceUUIDs() {
					a.ServiceUUIDs = append(a.ServiceUUIDs, u.String())
				}
				for _, sd := range r.ServiceData() {
					a.ServiceData = append(a.ServiceData, ServiceData{UUID: sd.UUID.String(), Data: append([]byte(nil), sd.Data...)})
				}
				h.adv(a)
			})
			if err != nil && ctx.Err() == nil {
				h.state(StateError, err.Error())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}
