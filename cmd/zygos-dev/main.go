// Command zygos-dev serves the frontend and the Go facade over HTTP for
// development: open the printed address in any browser to work on the GUI
// without building the app. It is a developer tool and not part of the
// shipped application. Bluetooth is simulated (a macOS process needs a
// signed bundle with a usage description to scan), dialogs use temporary files.
//
//	go run ./cmd/zygos-dev --seed
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/heptau/zygos/internal/api"
	"github.com/heptau/zygos/internal/backup"
	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device/drivers"
	"github.com/heptau/zygos/internal/exporter"
	"github.com/heptau/zygos/internal/matcher"
	"github.com/heptau/zygos/internal/pipeline"
	"github.com/heptau/zygos/internal/store"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8099", "listen address (loopback only)")
	dir := flag.String("data-dir", "", "data directory (default: a new temporary one)")
	frontend := flag.String("frontend", "frontend", "frontend directory")
	seed := flag.Bool("seed", false, "fill an empty database with a demo household")
	noSim := flag.Bool("no-sim", false, "do not simulate a scale stepping on (quiet screenshots)")
	flag.Parse()
	if host, _, err := net.SplitHostPort(*addr); err != nil || (host != "127.0.0.1" && host != "localhost" && host != "::1") {
		log.Fatal("zygos-dev listens on loopback addresses only")
	}
	if *dir == "" {
		d, err := os.MkdirTemp("", "zygos-dev-")
		if err != nil {
			log.Fatal(err)
		}
		*dir = d
	}
	st, err := store.Open(filepath.Join(*dir, "scale.db"))
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	events := newBroker()
	mon := ble.NewMonitor()
	h := &devHost{events: events, dir: *dir}
	exp := exporter.New(exporter.Config{Store: st, Open: exporter.FolderOpener(st)})
	bk := backup.New(backup.Config{Store: st, Open: backup.Folder(st).Opener()})
	registry := drivers.All()
	a := api.New(api.Config{Store: st, Exporter: exp, Monitor: mon, Host: h, Version: "dev", DataDir: *dir, Backups: bk, Registry: registry})

	if *seed {
		if err := seedHousehold(a); err != nil {
			log.Fatal(err)
		}
	}
	pipe := pipeline.New(pipeline.Config{
		Store: st, Registry: registry,
		Matcher: func() matcher.Config { return matcher.ConfigFromStore(context.Background(), st) },
		Emit:    events.publish,
		Changed: func(kinds ...string) { exp.Notify(); events.publish("data:changed", kinds) },
		Logf:    log.Printf,
	})
	mon.Annotate = pipe.Annotate
	go pipe.Run(context.Background())
	go simulateScanner(mon, pipe, !*noSim)
	go func() {
		for range time.Tick(500 * time.Millisecond) {
			events.publish("scanner:status", a.ScannerStatus())
		}
	}()
	go exp.Run(context.Background())

	mux := http.NewServeMux()
	mux.HandleFunc("/__dev/shim.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		io.WriteString(w, shim)
	})
	mux.HandleFunc("/__dev/events", events.serve)
	mux.HandleFunc("/__dev/rpc/", rpc(a))
	files := http.FileServer(http.Dir(*frontend))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			raw, err := os.ReadFile(filepath.Join(*frontend, "index.html"))
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			raw = bytes.Replace(raw, []byte("</head>"), []byte(`<script src="/__dev/shim.js"></script></head>`), 1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(raw)
			return
		}
		files.ServeHTTP(w, r)
	})
	fmt.Printf("zygos-dev: http://%s  (data in %s)\n", *addr, *dir)
	log.Fatal(http.ListenAndServe(*addr, mux))
}

// --- host: events and dialogs ------------------------------------------------------

type devHost struct {
	events *broker
	dir    string
}

func (h *devHost) Emit(event string, data any) { h.events.publish(event, data) }
func (h *devHost) PickFolder(string) (string, []byte, error) {
	d := filepath.Join(h.dir, "export")
	return d, nil, os.MkdirAll(d, 0o755)
}
func (h *devHost) SaveFile(_, name string) (string, error) { return filepath.Join(h.dir, name), nil }
func (h *devHost) OpenFile(string) (string, error)         { return "", api.ErrCancelled }

// --- server-sent events ----------------------------------------------------------------

type broker struct {
	mu   sync.Mutex
	subs map[chan []byte]struct{}
}

func newBroker() *broker { return &broker{subs: map[chan []byte]struct{}{}} }

func (b *broker) publish(event string, data any) {
	payload, _ := json.Marshal(map[string]any{"event": event, "data": data})
	b.mu.Lock()
	defer b.mu.Unlock()
	for c := range b.subs {
		select {
		case c <- payload:
		default:
		}
	}
}

func (b *broker) serve(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no streaming", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	c := make(chan []byte, 32)
	b.mu.Lock()
	b.subs[c] = struct{}{}
	b.mu.Unlock()
	defer func() { b.mu.Lock(); delete(b.subs, c); b.mu.Unlock() }()
	fl.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case p := <-c:
			fmt.Fprintf(w, "data: %s\n\n", p)
			fl.Flush()
		}
	}
}

// --- RPC: any exported method of *api.API, called with a JSON array of arguments ------------

func rpc(a *api.API) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/__dev/rpc/")
		m := reflect.ValueOf(a).MethodByName(name)
		if !m.IsValid() {
			http.Error(w, "no such method "+name, 404)
			return
		}
		var raw []json.RawMessage
		if body, _ := io.ReadAll(r.Body); len(body) > 0 {
			if err := json.Unmarshal(body, &raw); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
		}
		mt := m.Type()
		if len(raw) != mt.NumIn() {
			http.Error(w, fmt.Sprintf("%s takes %d arguments, got %d", name, mt.NumIn(), len(raw)), 400)
			return
		}
		args := make([]reflect.Value, mt.NumIn())
		for i := range args {
			p := reflect.New(mt.In(i))
			if err := json.Unmarshal(raw[i], p.Interface()); err != nil {
				http.Error(w, fmt.Sprintf("argument %d: %v", i+1, err), 400)
				return
			}
			args[i] = p.Elem()
		}
		out := m.Call(args)
		var result any
		for _, v := range out {
			if e, ok := v.Interface().(error); ok && e != nil {
				http.Error(w, e.Error(), 500)
				return
			}
			if !(v.Type().Implements(reflect.TypeOf((*error)(nil)).Elem())) {
				result = v.Interface()
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(result)
	}
}

// The browser-side stand-in for the Wails runtime: window.go.api.API.* over fetch, EventsOn over SSE.
const shim = `
(() => {
  const listeners = {};
  // ?static: no event stream (a headless screenshot would wait for it forever)
  if (!new URLSearchParams(location.search).has("static")) {
    const es = new EventSource("/__dev/events");
    es.onmessage = (m) => { const { event, data } = JSON.parse(m.data); (listeners[event] || []).forEach((cb) => cb(data)); };
  }
  window.runtime = {
    EventsOn: (name, cb) => { (listeners[name] ||= []).push(cb); },
    BrowserOpenURL: (url) => console.log("open", url),
  };
  window.go = { api: { API: new Proxy({}, { get: (_, name) => async (...args) => {
    const r = await fetch("/__dev/rpc/" + name, { method: "POST", body: JSON.stringify(args) });
    const text = await r.text();
    if (!r.ok) throw text.trim();
    return text ? JSON.parse(text) : null;
  } }) } };
})();
`

// --- simulated scanner ------------------------------------------------------------------

func simulateScanner(mon *ble.Monitor, pipe *pipeline.Pipeline, weighings bool) {
	h := mon.Handler()
	h.OnState(ble.StateListening, "")
	feed := func(a ble.Advertisement) { h.OnAdv(a); pipe.Handle(a) }
	rnd := rand.New(rand.NewSource(1))
	var counter byte

	// Frames of an OKOK scale of the "C0" family: weight in hundredths of kg big endian, properties 0x24 (moving) / 0x25 (final).
	frame := func(kg float64, final bool) []byte {
		counter++
		raw := int(math.Round(kg * 100))
		props := byte(0x24)
		if final {
			props = 0x25
		}
		return []byte{0xC0, counter, byte(raw >> 8), byte(raw), 0x13, 0x88, 0, 0, props, 0, 0, 0, 0, 0, 0}
	}
	send := func(kg float64, final bool) {
		feed(ble.Advertisement{At: time.Now(), Address: "SIM-SCALE", LocalName: "Yoda0", RSSI: -58 - rnd.Intn(5), ManufacturerData: frame(kg, final)})
	}
	if weighings {
		go simulateWeighings(send, rnd)
	}
	for range time.Tick(time.Second) { // the scale at rest and a phone in the room
		if weighings {
			send(0, false)
		}
		feed(ble.Advertisement{At: time.Now(), Address: "A3C9-PHONE", RSSI: -70, ManufacturerData: []byte{0x4c, 0x00, 0x10, 0x05}})
	}
}

func simulateWeighings(send func(float64, bool), rnd *rand.Rand) {
	people := []float64{81.0, 60.2, 36.0, 95.5} // somebody steps on the scale every 25 seconds
	for i := 0; ; i++ {
		if i == 0 {
			time.Sleep(8 * time.Second)
		} else {
			time.Sleep(25 * time.Second)
		}
		kg := people[i%len(people)] + rnd.NormFloat64()*0.3
		for _, w := range []float64{kg * 0.2, kg * 0.7, kg + 1.5, kg - 0.4} {
			send(w, false)
			time.Sleep(250 * time.Millisecond)
		}
		for j := 0; j < 20; j++ { // the final result, repeated
			send(kg, true)
			time.Sleep(500 * time.Millisecond)
		}
		send(0, false)
	}
}

// --- demo household ------------------------------------------------------------------------

func seedHousehold(a *api.API) error {
	ptr := func(i int64) *int64 { return &i }
	jan, err := a.SavePerson(api.PersonInput{Slug: "jan", Name: "Jan Novák", Sex: "M", BirthDate: "1985-03-02", ToleranceKg: 2.5})
	if err != nil {
		return err
	}
	eva, _ := a.SavePerson(api.PersonInput{Slug: "marie", Name: "Marie Nováková", Sex: "F", BirthDate: "1988-09-14", ToleranceKg: 2})
	kuba, _ := a.SavePerson(api.PersonInput{Slug: "kuba", Name: "Kuba", Sex: "M", BirthDate: "2015-04-02", ToleranceKg: 1.5})
	bath, _ := a.AddManualScale("Bathroom")
	bed, _ := a.AddManualScale("Bedroom")
	a.SetCalibration(bath.ID, -0.5, 1)
	a.SetCalibration(bed.ID, 0.4, 1)

	now := time.Now()
	for _, h := range []struct {
		p    int64
		days int
		cm   float64
	}{{jan.ID, 700, 180.0}, {jan.ID, 60, 180.4}, {eva.ID, 400, 167.0}, {kuba.ID, 480, 133.5}, {kuba.ID, 200, 138.0}, {kuba.ID, 40, 141.5}} {
		if err := a.SaveHeight(h.p, now.AddDate(0, 0, -h.days).Format("2006-01-02"), h.cm); err != nil {
			return err
		}
	}
	rnd := rand.New(rand.NewSource(7))
	add := func(p int64, scale int64, days int, hour int, kg float64, imp int) {
		at := time.Date(now.Year(), now.Month(), now.Day(), hour, 10+rnd.Intn(40), 0, 0, time.Local).AddDate(0, 0, -days)
		in := api.MeasurementInput{PersonID: ptr(p), ScaleID: ptr(scale), MeasuredAt: at.Format("2006-01-02T15:04"), WeightKg: math.Round(kg*20) / 20}
		if imp > 0 {
			in.ImpedanceOhm = &imp
		}
		if _, err := a.AddMeasurement(in); err != nil {
			log.Println("seed:", err)
		}
	}
	for d := 420; d >= 1; d -= 3 {
		scale := bath.ID
		if d%2 == 0 {
			scale = bed.ID
		}
		t := float64(420-d) / 420
		add(jan.ID, scale, d, 6+rnd.Intn(2), 84.0-3.2*t+rnd.NormFloat64()*0.35+0.5, 505+int(12*t)+rnd.Intn(15))
		if d%6 == 0 {
			add(eva.ID, bath.ID, d, 7, 61.5+1.2*math.Sin(t*5)+rnd.NormFloat64()*0.3+0.5, 560+rnd.Intn(20))
		}
		if d%14 == 0 {
			add(kuba.ID, bed.ID, d, 8, 29.0+7.0*t+rnd.NormFloat64()*0.2-0.4, 690-int(20*t)+rnd.Intn(10))
		}
	}
	for _, u := range []struct {
		days int
		kg   float64
	}{{2, 96.4}, {1, 71.0}, {0, 118.2}} {
		a.AddMeasurement(api.MeasurementInput{ScaleID: ptr(bath.ID), MeasuredAt: now.AddDate(0, 0, -u.days).Format("2006-01-02T15:04"), WeightKg: u.kg})
	}
	return nil
}
