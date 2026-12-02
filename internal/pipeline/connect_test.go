package pipeline

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
	"github.com/heptau/zygos/internal/device/gatttest"
	"github.com/heptau/zygos/internal/store"
)

// gattDriver is a connectable test driver: it recognises the name "GATT",
// emits a settling and a final reading and remembers a config value.
type gattDriver struct{}

func (gattDriver) ID() string { return "gatt" }
func (gattDriver) Match(a ble.Advertisement) (string, bool) {
	return "Test GATT scale", a.LocalName == "GATT"
}
func (gattDriver) Decode(ble.Advertisement) (*device.Reading, error) { return nil, device.ErrUnsupported }
func (gattDriver) Services(ble.Advertisement) []string             { return []string{"fff0"} }
func (gattDriver) Measure(_ context.Context, a ble.Advertisement, s device.Session) error {
	if !s.Link.Has("fff0", "fff1") {
		return errors.New("no characteristic")
	}
	imp := 500
	s.Emit(device.Reading{At: a.At, WeightKg: 70.1, Protocol: "gatt"})
	s.Emit(device.Reading{At: a.At, WeightKg: 70.2, Final: true, ImpedanceOhm: &imp, Protocol: "gatt"})
	s.Emit(device.Reading{At: a.At.Add(-24 * time.Hour), WeightKg: 70.2, Final: true, Protocol: "gatt"}) // a stored one
	return s.SaveConfig(device.Config{"slot": "3"})
}

// keyedDriver needs the config value "key" = "ok" to decode frames named "KEYED".
type keyedDriver struct{}

func (keyedDriver) ID() string { return "keyed" }
func (keyedDriver) Match(a ble.Advertisement) (string, bool) {
	return "Keyed scale", a.LocalName == "KEYED"
}
func (keyedDriver) Decode(a ble.Advertisement) (*device.Reading, error) { return keyedDriver{}.DecodeWith(a, nil) }
func (keyedDriver) ConfigFields() []device.ConfigField              { return []device.ConfigField{{Key: "key"}} }
func (keyedDriver) DecodeWith(a ble.Advertisement, c device.Config) (*device.Reading, error) {
	if c["key"] != "ok" {
		return nil, device.ErrNeedsConfig
	}
	return &device.Reading{At: a.At, WeightKg: 64.5, Final: true, Protocol: "keyed"}, nil
}

type fakeConnector struct {
	mu    sync.Mutex
	calls int
	fail  bool
}

func (f *fakeConnector) Connect(_ context.Context, address string, services []string) (ble.GATT, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.fail {
		return nil, errors.New("out of range")
	}
	return gatttest.New("fff0/fff1"), nil
}

func (f *fakeConnector) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func setupDrivers(t *testing.T, conn ble.Connector) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "scale.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e := &env{st: st, ev: &events{}, now: t0}
	e.p = New(Config{Store: st, Registry: device.NewRegistry(gattDriver{}, keyedDriver{}), Emit: e.ev.emit, Changed: e.ev.changed,
		Connector: conn, Logf: func(f string, a ...any) { t.Logf("pipeline: "+f, a...) }, Now: func() time.Time { return e.now }})
	return e
}

func (e *env) named(name string, sec float64) {
	e.now = at(sec)
	e.p.process(ctx, ble.Advertisement{At: at(sec), Address: "ADDR-" + name, LocalName: name})
}

// drain runs the worker's handling of session results until the session ended.
func (e *env) drain(t *testing.T) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for len(e.p.active) > 0 {
		select {
		case w := <-e.p.gattReadings:
			if w.Reading.Final {
				e.p.onWeighing(w)
			}
		case key := <-e.p.ended:
			delete(e.p.active, key)
		case <-deadline:
			t.Fatal("session did not end")
		}
	}
	for { // readings queued before the end was noticed
		select {
		case w := <-e.p.gattReadings:
			if w.Reading.Final {
				e.p.onWeighing(w)
			}
		default:
			return
		}
	}
}

func TestConnectableScale(t *testing.T) {
	conn := &fakeConnector{}
	e := setupDrivers(t, conn)
	e.named("GATT", 0)
	if conn.count() != 0 || e.ev.count(EventScaleFound) != 1 {
		t.Fatalf("a pending scale must not be connected: %d", conn.count())
	}
	devs, _ := e.st.ListDevices(ctx)
	if err := e.st.SetDeviceStatus(ctx, devs[0].ID, store.DeviceApproved); err != nil {
		t.Fatal(err)
	}
	e.named("GATT", 31) // after TouchEvery the status is re-read
	if len(e.p.active) != 1 {
		t.Fatal("no session started")
	}
	e.named("GATT", 32) // a session is running: no second connection
	e.drain(t)
	if conn.count() != 1 {
		t.Fatalf("connect calls %d", conn.count())
	}
	ms, _ := e.st.ListMeasurements(ctx, store.MeasurementFilter{})
	if len(ms) != 2 || e.ev.count(EventMeasurement) != 2 {
		t.Fatalf("measurements %+v", ms)
	}
	dev, _ := e.st.GetDevice(ctx, devs[0].ID)
	if dev.Config["slot"] != "3" {
		t.Errorf("config not saved: %v", dev.Config)
	}
	e.named("GATT", 40) // within the backoff
	if conn.count() != 1 {
		t.Errorf("reconnected within the backoff: %d", conn.count())
	}
	e.named("GATT", 60)
	e.drain(t)
	if conn.count() != 2 {
		t.Errorf("no reconnect after the backoff: %d", conn.count())
	}
}

func TestConnectFailureAndNoConnector(t *testing.T) {
	conn := &fakeConnector{fail: true}
	e := setupDrivers(t, conn)
	e.named("GATT", 0)
	devs, _ := e.st.ListDevices(ctx)
	_ = e.st.SetDeviceStatus(ctx, devs[0].ID, store.DeviceApproved)
	e.named("GATT", 31)
	e.drain(t)
	if conn.count() != 1 || e.ev.count(EventMeasurement) != 0 {
		t.Errorf("%d %d", conn.count(), e.ev.count(EventMeasurement))
	}

	e2 := setupDrivers(t, nil)
	e2.named("GATT", 0)
	if len(e2.p.active) != 0 {
		t.Error("session without a connector")
	}
}

func TestKeyedScaleWaitsForItsConfig(t *testing.T) {
	e := setupDrivers(t, nil)
	e.named("KEYED", 0)
	devs, _ := e.st.ListDevices(ctx)
	if len(devs) != 1 || e.ev.count(EventScaleFound) != 1 {
		t.Fatalf("a keyed scale must be registered before it has a key: %+v", devs)
	}
	_ = e.st.SetDeviceStatus(ctx, devs[0].ID, store.DeviceApproved)
	e.named("KEYED", 1)
	if !e.p.scales["keyed|ADDR-KEYED"].needsConfig {
		t.Error("needsConfig not set")
	}
	_ = e.st.SetDeviceConfig(ctx, devs[0].ID, map[string]string{"key": "ok"})
	e.named("KEYED", 40) // the config is re-read with the status
	ms, _ := e.st.ListMeasurements(ctx, store.MeasurementFilter{})
	if len(ms) != 1 || ms[0].WeightKg != 64.5 {
		t.Errorf("%+v", ms)
	}
}
