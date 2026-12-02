// Package pipeline is the road of a reading from the air to the database:
// advertisement -> driver -> scale registry (new scales wait for approval)
// -> weighing tracker -> raw measurement stored -> matcher -> events for the GUI.
// One goroutine owns all of it (Run), so the Bluetooth callback only queues.
package pipeline

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
	"github.com/heptau/zygos/internal/matcher"
	"github.com/heptau/zygos/internal/session"
	"github.com/heptau/zygos/internal/store"
)

// Events sent through Config.Emit.
const (
	// EventScaleFound: a recognised scale was seen for the first time. Data: ScaleEvent.
	EventScaleFound = "scale:found"
	// EventPendingWeighing: a weighing on a scale that is not approved was not stored. Data: ScaleEvent.
	EventPendingWeighing = "scale:pending_weighing"
	// EventMeasurement: a measurement was stored. Data: MeasurementEvent.
	EventMeasurement = "measurement:new"
	// EventLive: a scale is reporting a weight right now (also while it settles). Data: LiveEvent.
	EventLive = "scale:live"
)

// LiveEvent is one live reading of an approved scale, for the big weighing dialog.
type LiveEvent struct {
	Scale    int64   `json:"scale_id"`
	Name     string  `json:"scale_name"`
	Driver   string  `json:"driver"`
	WeightKg float64 `json:"weight_kg"` // corrected
	Final    bool    `json:"final"`
}

// ScaleEvent describes a scale in an event.
type ScaleEvent struct {
	ID       int64   `json:"id"`
	Name     string  `json:"name"`
	Model    string  `json:"model"`
	WeightKg float64 `json:"weight_kg,omitempty"`
}

// MeasurementEvent describes a stored measurement.
type MeasurementEvent struct {
	ID         int64   `json:"id"`
	ScaleID    int64   `json:"scale_id"`
	ScaleName  string  `json:"scale_name"`
	Driver     string  `json:"driver"`
	RawKg      float64 `json:"raw_kg"`
	WeightKg   float64 `json:"weight_kg"` // corrected
	Status     string  `json:"status"`
	PersonID   *int64  `json:"person_id"`
	PersonName string  `json:"person_name"`
}

// Config of a Pipeline.
type Config struct {
	Store    *store.Store
	Registry *device.Registry
	Session  session.Config
	// Matcher returns the matcher tuning (read fresh for every weighing); nil = defaults.
	Matcher func() matcher.Config
	// Emit sends an event to the GUI; Changed says that stored data changed
	// (the exporter and the GUI refresh). Both may be nil.
	Emit    func(event string, data any)
	Changed func(kinds ...string)
	// Logf reports problems (database errors); nil = silent.
	Logf func(format string, args ...any)
	// Now is the clock for Tick and bookkeeping; nil = time.Now.
	Now func() time.Time
	// QueueSize bounds the advertisements waiting for the worker (default 256).
	QueueSize int
	// TouchEvery is how often the last-seen time of a scale is written (default 30 s);
	// the scale's status and config are re-read as often.
	TouchEvery time.Duration
	// Connector opens GATT connections to connectable scales; nil = they are only registered.
	Connector ble.Connector
	// ConnectBackoff: the least time between two connection attempts to one scale (default 20 s).
	ConnectBackoff time.Duration
	// SessionTimeout bounds one connection to a scale (default 90 s).
	SessionTimeout time.Duration
}

// known is what the pipeline remembers about a scale between frames.
type known struct {
	id        int64
	name      string
	model     string
	driver    device.Driver
	lastTouch time.Time
	status    string
	config    device.Config
	offsetKg  float64
	factor    float64
	liveKg    float64
	liveFinal bool
	// needsConfig: the driver cannot decode the frames without values the user
	// has to enter (logged once).
	needsConfig bool
}

// Pipeline processes advertisements.
type Pipeline struct {
	cfg     Config
	queue   chan ble.Advertisement
	tracker *session.Tracker
	scales  map[string]*known // by "driver|address"; owned by the worker
	dropped atomic.Int64

	// Connected scales: sessions running (owned by the worker), last attempts,
	// readings and ends reported by the session goroutines.
	active       map[string]bool
	lastTry      map[string]time.Time
	gattReadings chan session.Weighing
	ended        chan string
}

// New creates a pipeline.
func New(cfg Config) *Pipeline {
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 256
	}
	if cfg.TouchEvery <= 0 {
		cfg.TouchEvery = 30 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.ConnectBackoff <= 0 {
		cfg.ConnectBackoff = 20 * time.Second
	}
	if cfg.SessionTimeout <= 0 {
		cfg.SessionTimeout = 90 * time.Second
	}
	p := &Pipeline{cfg: cfg, queue: make(chan ble.Advertisement, cfg.QueueSize), scales: map[string]*known{},
		active: map[string]bool{}, lastTry: map[string]time.Time{}, gattReadings: make(chan session.Weighing, 16), ended: make(chan string, 4)}
	p.tracker = session.NewTracker(cfg.Session, p.onWeighing)
	return p
}

// Handle queues an advertisement; it never blocks (the Bluetooth callback
// calls it). If the worker cannot keep up, the advertisement is dropped:
// a scale repeats its frames, so nothing is lost.
func (p *Pipeline) Handle(a ble.Advertisement) {
	select {
	case p.queue <- a:
	default:
		p.dropped.Add(1)
	}
}

// Dropped is how many advertisements were dropped because the queue was full.
func (p *Pipeline) Dropped() int64 { return p.dropped.Load() }

// Annotate tells whether an advertisement is a recognised scale ("okok: OKOK C0 (Yoda0)"), for diagnostics.
func (p *Pipeline) Annotate(a ble.Advertisement) string {
	if d, model, ok := p.cfg.Registry.Identify(a); ok {
		return d.ID() + ": " + model
	}
	return ""
}

// Run processes queued advertisements and ticks the tracker until ctx ends.
func (p *Pipeline) Run(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case a := <-p.queue:
			p.process(ctx, a)
		case <-tick.C:
			p.tracker.Tick(p.cfg.Now())
		case w := <-p.gattReadings:
			// A connected scale reports finished measurements itself (also stored ones, which the
			// broadcast weighing tracker would take for repetitions).
			if k := p.scales[w.Key]; k != nil {
				p.live(k, w.Reading)
			}
			if w.Reading.Final && w.Reading.WeightKg >= p.cfg.Session.Effective().MinWeightKg {
				p.onWeighing(w)
			}
		case key := <-p.ended:
			delete(p.active, key)
		}
	}
}

func (p *Pipeline) logf(format string, args ...any) {
	if p.cfg.Logf != nil {
		p.cfg.Logf(format, args...)
	}
}

func (p *Pipeline) emit(event string, data any) {
	if p.cfg.Emit != nil {
		p.cfg.Emit(event, data)
	}
}

func (p *Pipeline) changed(kinds ...string) {
	if p.cfg.Changed != nil {
		p.cfg.Changed(kinds...)
	}
}

func scaleKey(d device.Driver, address string) string { return d.ID() + "|" + address }

// process handles one advertisement in the worker.
func (p *Pipeline) process(ctx context.Context, a ble.Advertisement) {
	drv, model, ok := p.cfg.Registry.Identify(a)
	if !ok {
		return
	}
	key := scaleKey(drv, a.Address)
	k := p.scales[key]
	if k == nil || p.cfg.Now().Sub(k.lastTouch) >= p.cfg.TouchEvery {
		dev, created, err := p.cfg.Store.TouchDevice(ctx, drv.ID(), a.Address, model, a.At)
		if err != nil {
			p.logf("scale registry: %v", err)
			return
		}
		needs := k != nil && k.needsConfig
		k = &known{id: dev.ID, name: dev.Name, model: dev.Model, driver: drv, lastTouch: p.cfg.Now(),
			status: dev.Status, config: dev.Config, needsConfig: needs, offsetKg: dev.WeightOffsetKg, factor: dev.WeightScaleFactor}
		p.scales[key] = k
		if created {
			p.emit(EventScaleFound, ScaleEvent{ID: dev.ID, Name: dev.Name, Model: dev.Model})
			p.changed("scales")
		}
	}
	if k.status == store.DeviceIgnored {
		return
	}
	if c, ok := drv.(device.Connectable); ok {
		p.maybeConnect(ctx, key, k, c, a)
		return
	}
	var reading *device.Reading
	var err error
	if kd, ok := drv.(device.KeyedDriver); ok {
		reading, err = kd.DecodeWith(a, k.config)
	} else {
		reading, err = drv.Decode(a)
	}
	if err != nil {
		if errors.Is(err, device.ErrNeedsConfig) && !k.needsConfig {
			k.needsConfig = true
			p.logf("scale %q: %v", k.name, err)
		}
		return
	}
	k.needsConfig = false
	p.live(k, *reading)
	p.tracker.Feed(key, *reading)
}

// live reports a weight on the scale to the GUI, only when the weight or the final flag
// changed (a scale repeats its result for a long time). Scales at rest (below the weighing
// minimum) and scales that are not approved are not reported.
func (p *Pipeline) live(k *known, r device.Reading) {
	if r.WeightKg < p.cfg.Session.Effective().MinWeightKg {
		k.liveKg, k.liveFinal = 0, false
		return
	}
	if k.status != store.DeviceApproved || (r.WeightKg == k.liveKg && r.Final == k.liveFinal) {
		return
	}
	k.liveKg, k.liveFinal = r.WeightKg, r.Final
	factor := k.factor
	if factor == 0 {
		factor = 1
	}
	p.emit(EventLive, LiveEvent{Scale: k.id, Name: k.name, Driver: k.driver.ID(), WeightKg: r.WeightKg*factor + k.offsetKg, Final: r.Final})
}

// maybeConnect starts a GATT session with an approved connectable scale that
// is advertising (it is awake: someone stepped on it), unless one is running
// or the last attempt was too recent.
func (p *Pipeline) maybeConnect(ctx context.Context, key string, k *known, c device.Connectable, a ble.Advertisement) {
	if p.cfg.Connector == nil || k.status != store.DeviceApproved || p.active[key] {
		return
	}
	if last, ok := p.lastTry[key]; ok && p.cfg.Now().Sub(last) < p.cfg.ConnectBackoff {
		return
	}
	p.active[key], p.lastTry[key] = true, p.cfg.Now()
	cfg := device.Config{}
	for k, v := range k.config {
		cfg[k] = v
	}
	id, name := k.id, k.name
	go func() {
		defer func() {
			select {
			case p.ended <- key:
			case <-ctx.Done():
			}
		}()
		sctx, cancel := context.WithTimeout(ctx, p.cfg.SessionTimeout)
		defer cancel()
		link, err := p.cfg.Connector.Connect(sctx, a.Address, c.Services(a))
		if err != nil {
			p.logf("scale %q: connecting: %v", name, err)
			return
		}
		defer link.Close()
		err = c.Measure(sctx, a, device.Session{
			Link: link, Config: cfg,
			SaveConfig: func(cfg device.Config) error {
				return p.cfg.Store.SetDeviceConfig(context.Background(), id, cfg)
			},
			Emit: func(r device.Reading) {
				select {
				case p.gattReadings <- session.Weighing{Key: key, Reading: r}:
				case <-ctx.Done():
				}
			},
			Logf: func(format string, args ...any) { p.logf("scale %q: "+format, append([]any{name}, args...)...) },
		})
		if err != nil {
			p.logf("scale %q: session: %v", name, err)
		}
	}()
}

// onWeighing stores a finished weighing (called by the tracker, in the worker).
func (p *Pipeline) onWeighing(w session.Weighing) {
	ctx := context.Background()
	k := p.scales[w.Key]
	if k == nil {
		return
	}
	dev, err := p.cfg.Store.GetDevice(ctx, k.id) // the status may have changed since the last frame
	if err != nil {
		p.logf("scale %d: %v", k.id, err)
		return
	}
	r := w.Reading
	switch dev.Status {
	case store.DeviceIgnored:
		return
	case store.DevicePending:
		p.emit(EventPendingWeighing, ScaleEvent{ID: dev.ID, Name: dev.Name, Model: dev.Model, WeightKg: r.WeightKg})
		return
	}

	m := store.Measurement{
		MeasuredAt: r.At, ReceivedAt: p.cfg.Now(), Source: store.SourceBLE, DeviceID: &dev.ID, Status: store.StatusUnassigned,
		WeightKg: r.WeightKg, ImpedanceOhm: r.ImpedanceOhm, ImpedanceHighOhm: r.ImpedanceHighOhm, HeartRateBPM: r.HeartRateBPM,
		Driver: dev.Driver, ProtocolVersion: r.Protocol, RawPayload: hex.EncodeToString(r.Raw),
	}
	if len(r.Extra) > 0 {
		if raw, err := json.Marshal(r.Extra); err == nil {
			m.ExtraJSON = string(raw)
		}
	}
	saved, err := p.cfg.Store.InsertMeasurement(ctx, m)
	if err != nil {
		p.logf("storing a measurement of %q: %v", dev.Name, err)
		return
	}
	mcfg := matcher.Config{}
	if p.cfg.Matcher != nil {
		mcfg = p.cfg.Matcher()
	}
	res, err := matcher.Assign(ctx, p.cfg.Store, saved.ID, mcfg)
	if err != nil {
		p.logf("matching measurement %d: %v", saved.ID, err)
	}
	ev := MeasurementEvent{ID: saved.ID, ScaleID: dev.ID, ScaleName: dev.Name, Driver: dev.Driver, RawKg: r.WeightKg, Status: store.StatusUnassigned,
		WeightKg: r.WeightKg*dev.WeightScaleFactor + dev.WeightOffsetKg}
	if res.PersonID != nil {
		ev.Status, ev.PersonID = store.StatusAuto, res.PersonID
		if person, err := p.cfg.Store.GetPerson(ctx, *res.PersonID); err == nil {
			ev.PersonName = person.Name
		}
	}
	p.emit(EventMeasurement, ev)
	p.changed("measurements")
}
