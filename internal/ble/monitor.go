package ble

import (
	"encoding/hex"
	"sort"
	"sync"
	"time"
)

// Seen is what the monitor remembers about one device it heard.
type Seen struct {
	Address    string `json:"address"`
	Name       string `json:"name"`
	RSSI       int    `json:"rssi"`
	Mfr        string `json:"mfr"`        // manufacturer data, hex
	Svc        string `json:"svc"`        // service data, "uuid:hex" separated by spaces
	Recognised string `json:"recognised"` // "okok: OKOK C0 (Yoda0)" when a driver knows the frame, else ""
	Count      int    `json:"count"`
	Changed    int    `json:"changed"` // how often the payload changed: shows that repeated packets arrive
	Last       int64  `json:"last"`    // unix ms
}

// Status is a snapshot of the scanner for the GUI.
type Status struct {
	State   State  `json:"state"`
	Detail  string `json:"detail"`
	LastAdv int64  `json:"last_adv"` // unix ms of the last packet, 0 = none yet
	Devices []Seen `json:"devices"`
}

// Monitor collects scanner output (state and heard devices) for display.
type Monitor struct {
	// Annotate, if set, labels advertisements that a driver recognises (it must be cheap).
	Annotate func(Advertisement) string

	mu      sync.Mutex
	state   State
	detail  string
	lastAdv time.Time
	seen    map[string]*Seen
}

// NewMonitor creates an empty monitor.
func NewMonitor() *Monitor { return &Monitor{state: StateStarting, seen: map[string]*Seen{}} }

// Handler returns the scanner handler feeding this monitor.
func (m *Monitor) Handler() Handler { return Handler{OnState: m.onState, OnAdv: m.onAdv} }

func (m *Monitor) onState(s State, detail string) {
	m.mu.Lock()
	m.state, m.detail = s, detail
	m.mu.Unlock()
}

func (m *Monitor) onAdv(a Advertisement) {
	mfr := hex.EncodeToString(a.ManufacturerData)
	svc := ""
	for _, sd := range a.ServiceData {
		svc += sd.UUID + ":" + hex.EncodeToString(sd.Data) + " "
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastAdv = a.At
	d := m.seen[a.Address]
	if d == nil {
		d = &Seen{Address: a.Address}
		m.seen[a.Address] = d
	} else if d.Mfr != mfr || d.Svc != svc {
		d.Changed++
	}
	d.Name, d.RSSI, d.Mfr, d.Svc, d.Count, d.Last = a.LocalName, a.RSSI, mfr, svc, d.Count+1, a.At.UnixMilli()
	if m.Annotate != nil {
		d.Recognised = m.Annotate(a)
	}
}

// Snapshot returns the current state and the most recently heard devices (at most max).
func (m *Monitor) Snapshot(max int) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := Status{State: m.state, Detail: m.detail, Devices: []Seen{}}
	if !m.lastAdv.IsZero() {
		st.LastAdv = m.lastAdv.UnixMilli()
	}
	for _, d := range m.seen {
		st.Devices = append(st.Devices, *d)
	}
	sort.Slice(st.Devices, func(i, j int) bool {
		if st.Devices[i].Last != st.Devices[j].Last {
			return st.Devices[i].Last > st.Devices[j].Last
		}
		return st.Devices[i].Address < st.Devices[j].Address
	})
	if max > 0 && len(st.Devices) > max {
		st.Devices = st.Devices[:max]
	}
	return st
}
