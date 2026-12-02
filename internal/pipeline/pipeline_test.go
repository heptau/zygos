package pipeline

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
	"github.com/heptau/zygos/internal/device/okok"
	"github.com/heptau/zygos/internal/store"
)

var ctx = context.Background()

var t0 = time.Date(2026, 5, 1, 7, 30, 0, 0, time.UTC)

func at(sec float64) time.Time { return t0.Add(time.Duration(sec * float64(time.Second))) }

// c0 builds a frame of the C0 family: weight in hundredths of kg, final or not.
func c0(counter byte, hundredths int, final bool) []byte {
	m := make([]byte, 15)
	m[0], m[1] = 0xC0, counter
	m[2], m[3] = byte(hundredths>>8), byte(hundredths)
	m[4], m[5] = 0x13, 0x88
	m[8] = 0x24
	if final {
		m[8] = 0x25
	}
	return m
}

func advert(addr string, sec float64, m []byte) ble.Advertisement {
	return ble.Advertisement{At: at(sec), Address: addr, LocalName: "Yoda0", RSSI: -60, ManufacturerData: m}
}

type events struct {
	mu   sync.Mutex
	list []string
	data map[string][]any
	chg  []string
}

func (e *events) emit(name string, d any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.list = append(e.list, name)
	if e.data == nil {
		e.data = map[string][]any{}
	}
	e.data[name] = append(e.data[name], d)
}

func (e *events) changed(kinds ...string) {
	e.mu.Lock()
	e.chg = append(e.chg, kinds...)
	e.mu.Unlock()
}

func (e *events) count(name string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, x := range e.list {
		if x == name {
			n++
		}
	}
	return n
}

func (e *events) last(name string) any {
	e.mu.Lock()
	defer e.mu.Unlock()
	d := e.data[name]
	if len(d) == 0 {
		return nil
	}
	return d[len(d)-1]
}

type env struct {
	p   *Pipeline
	st  *store.Store
	ev  *events
	now time.Time
}

func setup(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "scale.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e := &env{st: st, ev: &events{}, now: t0}
	e.p = New(Config{Store: st, Registry: device.NewRegistry(okok.Driver{}), Emit: e.ev.emit, Changed: e.ev.changed,
		Logf: func(f string, a ...any) { t.Logf("pipeline: "+f, a...) }, Now: func() time.Time { return e.now }})
	return e
}

func (e *env) feed(addr string, sec float64, m []byte) {
	e.now = at(sec)
	e.p.process(ctx, advert(addr, sec, m))
}

func (e *env) tick(sec float64) {
	e.now = at(sec)
	e.p.tracker.Tick(e.now)
}

func (e *env) devices(t *testing.T) []store.Device {
	t.Helper()
	d, err := e.st.ListDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (e *env) measurements(t *testing.T) []store.Measurement {
	t.Helper()
	m, err := e.st.ListMeasurements(ctx, store.MeasurementFilter{Asc: true})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (e *env) approve(t *testing.T, addr string) store.Device {
	t.Helper()
	for _, d := range e.devices(t) {
		if d.Address == addr {
			if err := e.st.SetDeviceStatus(ctx, d.ID, store.DeviceApproved); err != nil {
				t.Fatal(err)
			}
			d.Status = store.DeviceApproved
			return d
		}
	}
	t.Fatalf("no device %s", addr)
	return store.Device{}
}

func person(t *testing.T, st *store.Store, slug string) store.Person {
	t.Helper()
	p, err := st.CreatePerson(ctx, store.Person{Slug: slug, Name: strings.ToUpper(slug[:1]) + slug[1:], Sex: "M", BirthDate: "1985-03-02"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUnknownAdvertisementsAreIgnored(t *testing.T) {
	e := setup(t)
	e.feed("PHONE", 0, []byte{0x4C, 0x00, 0x10, 0x05, 0x01})
	e.feed("SCALE", 1, c0(1, 7000, true)[:14]) // truncated: not a frame we decode
	if len(e.devices(t)) != 0 || len(e.measurements(t)) != 0 || len(e.ev.list) != 0 {
		t.Errorf("something was recorded: %v", e.ev.list)
	}
	if e.p.Annotate(advert("A", 0, c0(1, 7000, true))) == "" || e.p.Annotate(advert("B", 0, []byte{1, 2, 3})) != "" {
		t.Error("Annotate")
	}
}

func TestNewScaleWaitsForApproval(t *testing.T) {
	e := setup(t)
	e.feed("SCALE", 0, c0(1, 7040, false))
	e.feed("SCALE", 0.3, c0(2, 7040, true))
	devs := e.devices(t)
	if len(devs) != 1 || devs[0].Status != store.DevicePending || devs[0].Driver != "okok" || !strings.Contains(devs[0].Model, "Yoda0") {
		t.Fatalf("devices: %+v", devs)
	}
	if e.ev.count(EventScaleFound) != 1 {
		t.Errorf("found events: %v", e.ev.list)
	}
	if len(e.measurements(t)) != 0 {
		t.Error("a measurement was stored from a scale that is not approved")
	}
	pe, ok := e.ev.last(EventPendingWeighing).(ScaleEvent)
	if !ok || pe.WeightKg != 70.4 || pe.ID != devs[0].ID {
		t.Errorf("pending weighing event: %+v", e.ev.last(EventPendingWeighing))
	}
	// More frames do not announce the scale again.
	e.feed("SCALE", 40, c0(3, 6000, false))
	if e.ev.count(EventScaleFound) != 1 {
		t.Error("found twice")
	}
}

func TestApprovedScaleStoresTheRawReading(t *testing.T) {
	e := setup(t)
	e.feed("SCALE", 0, c0(1, 100, false)) // registers it
	dev := e.approve(t, "SCALE")

	e.feed("SCALE", 10, c0(5, 6980, false))
	e.feed("SCALE", 10.2, c0(6, 7045, true))
	ms := e.measurements(t)
	if len(ms) != 1 {
		t.Fatalf("stored %d measurements", len(ms))
	}
	m := ms[0]
	if m.WeightKg != 70.45 || m.Source != store.SourceBLE || m.DeviceID == nil || *m.DeviceID != dev.ID || m.Driver != "okok" ||
		m.ProtocolVersion != "okok-c0" || !m.MeasuredAt.Equal(at(10.2)) || m.Status != store.StatusUnassigned || m.PersonID != nil {
		t.Errorf("measurement: %+v", m)
	}
	if raw, _ := hex.DecodeString(m.RawPayload); len(raw) != 15 || raw[0] != 0xC0 || raw[8] != 0x25 {
		t.Errorf("raw payload %q", m.RawPayload)
	}
	var extra map[string]any
	if err := json.Unmarshal([]byte(m.ExtraJSON), &extra); err != nil || extra["counter"] != float64(6) {
		t.Errorf("extra %q %v", m.ExtraJSON, err)
	}
	if m.ImpedanceOhm != nil {
		t.Error("impedance must stay empty for OKOK broadcast frames")
	}
	me, ok := e.ev.last(EventMeasurement).(MeasurementEvent)
	if !ok || me.ID != m.ID || me.Status != "unassigned" || me.RawKg != 70.45 || me.ScaleName == "" {
		t.Errorf("event: %+v", e.ev.last(EventMeasurement))
	}
	if len(e.ev.chg) == 0 {
		t.Error("no change notification")
	}
}

func TestRepeatedFramesAreStoredOnce(t *testing.T) {
	e := setup(t)
	e.feed("SCALE", 0, c0(1, 100, false))
	e.approve(t, "SCALE")
	for i := 0; i < 100; i++ { // the scale repeats the final frame for 20 seconds
		e.feed("SCALE", 10+float64(i)*0.2, c0(byte(i), 7000, true))
	}
	if n := len(e.measurements(t)); n != 1 {
		t.Errorf("stored %d times", n)
	}
	// A pause, then another weighing of the same weight after the cooldown.
	e.tick(40)
	e.feed("SCALE", 60, c0(7, 7000, false))
	e.feed("SCALE", 60.2, c0(8, 7000, true))
	if n := len(e.measurements(t)); n != 2 {
		t.Errorf("stored %d, want 2", n)
	}
}

func TestMatchingUsesCalibrationAndHistory(t *testing.T) {
	e := setup(t)
	jan := person(t, e.st, "jan")
	eva := person(t, e.st, "eva")
	e.feed("SCALE", 0, c0(1, 100, false))
	dev := e.approve(t, "SCALE")
	if err := e.st.UpdateDeviceCalibration(ctx, dev.ID, -1.0, 1); err != nil { // reads 1 kg too high
		t.Fatal(err)
	}
	for _, h := range []struct {
		p  store.Person
		kg float64
	}{{jan, 70.0}, {eva, 55.0}} {
		_, err := e.st.InsertMeasurement(ctx, store.Measurement{MeasuredAt: at(-86400), Source: store.SourceManual, WeightKg: h.kg, PersonID: &h.p.ID, Status: store.StatusManual})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Raw 71.2 - 1.0 = 70.2: Jan's.
	e.feed("SCALE", 10, c0(2, 7120, false))
	e.feed("SCALE", 10.2, c0(3, 7120, true))
	me, ok := e.ev.last(EventMeasurement).(MeasurementEvent)
	if !ok || me.Status != "auto" || me.PersonID == nil || *me.PersonID != jan.ID || me.PersonName != "Jan" || me.RawKg != 71.2 || me.WeightKg < 70.19 || me.WeightKg > 70.21 {
		t.Fatalf("event: %+v", me)
	}
	got := e.measurements(t)
	last := got[len(got)-1]
	if last.PersonID == nil || *last.PersonID != jan.ID || last.Status != store.StatusAuto || last.WeightKg != 71.2 {
		t.Errorf("stored: %+v", last)
	}
	// A visitor stays in the queue.
	e.tick(40)
	e.feed("SCALE", 60, c0(4, 9500, false))
	e.feed("SCALE", 60.2, c0(5, 9500, true))
	if me := e.ev.last(EventMeasurement).(MeasurementEvent); me.Status != "unassigned" || me.PersonID != nil {
		t.Errorf("visitor: %+v", me)
	}
}

func TestIgnoredScaleStoresNothing(t *testing.T) {
	e := setup(t)
	e.feed("SCALE", 0, c0(1, 100, false))
	devs := e.devices(t)
	if err := e.st.SetDeviceStatus(ctx, devs[0].ID, store.DeviceIgnored); err != nil {
		t.Fatal(err)
	}
	e.feed("SCALE", 10, c0(2, 7000, false))
	e.feed("SCALE", 10.2, c0(3, 7000, true))
	if len(e.measurements(t)) != 0 || e.ev.count(EventPendingWeighing) != 0 || e.ev.count(EventMeasurement) != 0 {
		t.Errorf("an ignored scale produced %v", e.ev.list)
	}
}

func TestApprovalIsNoticedBetweenFrames(t *testing.T) {
	e := setup(t)
	e.feed("SCALE", 0, c0(1, 6000, false))
	e.feed("SCALE", 0.2, c0(2, 6000, false)) // somebody is on the scale while the scale is still pending ...
	e.approve(t, "SCALE")                    // ... and the user approves it during the weighing
	e.feed("SCALE", 0.4, c0(3, 6000, true))
	if len(e.measurements(t)) != 1 {
		t.Error("the approval made during the weighing was not seen")
	}
}

func TestTwoScalesAreIndependent(t *testing.T) {
	e := setup(t)
	e.feed("BATH", 0, c0(1, 100, false))
	e.feed("BED", 0, c0(1, 100, false))
	e.approve(t, "BATH")
	e.approve(t, "BED")
	e.feed("BATH", 10, c0(2, 7000, true))
	e.feed("BED", 11, c0(2, 7000, true))
	ms := e.measurements(t)
	if len(ms) != 2 || *ms[0].DeviceID == *ms[1].DeviceID {
		t.Errorf("%+v", ms)
	}
}

func TestSilenceCompletesAWeighingWithoutAFinalFrame(t *testing.T) {
	e := setup(t)
	e.feed("SCALE", 0, c0(1, 100, false))
	e.approve(t, "SCALE")
	for i := 0; i < 4; i++ {
		e.feed("SCALE", 10+float64(i)*0.3, c0(byte(i), 6480, false))
	}
	if len(e.measurements(t)) != 0 {
		t.Fatal("stored too early")
	}
	e.tick(20)
	if ms := e.measurements(t); len(ms) != 1 || ms[0].WeightKg != 64.8 {
		t.Errorf("%+v", ms)
	}
}

func TestHandleNeverBlocksAndRunWorks(t *testing.T) {
	e := setup(t)
	small := New(Config{Store: e.st, Registry: device.NewRegistry(okok.Driver{}), QueueSize: 2})
	done := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ {
			small.Handle(advert("S", float64(i), c0(1, 7000, true)))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Handle blocked")
	}
	if small.Dropped() != 998 {
		t.Errorf("dropped %d", small.Dropped())
	}

	// The real worker: frames in, a stored measurement out.
	st := e.st
	var mu sync.Mutex
	var seen []string
	p := New(Config{Store: st, Registry: device.NewRegistry(okok.Driver{}), Emit: func(n string, _ any) { mu.Lock(); seen = append(seen, n); mu.Unlock() }})
	runCtx, cancel := context.WithCancel(ctx)
	finished := make(chan struct{})
	go func() { p.Run(runCtx); close(finished) }()
	now := time.Now()
	frame := func(d float64, m []byte) ble.Advertisement {
		return ble.Advertisement{At: now.Add(time.Duration(d * float64(time.Second))), Address: "LIVE", LocalName: "Yoda0", ManufacturerData: m}
	}
	p.Handle(frame(0, c0(1, 100, false)))
	deadline := time.Now().Add(5 * time.Second)
	for {
		devs, _ := st.ListDevices(ctx)
		if len(devs) == 1 {
			_ = st.SetDeviceStatus(ctx, devs[0].ID, store.DeviceApproved)
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the scale was not registered")
		}
		time.Sleep(5 * time.Millisecond)
	}
	p.Handle(frame(1, c0(2, 8120, false)))
	p.Handle(frame(1.2, c0(3, 8120, true)))
	for {
		if ms, _ := st.ListMeasurements(ctx, store.MeasurementFilter{}); len(ms) == 1 && ms[0].WeightKg == 81.2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no measurement from the running pipeline")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop")
	}
}
