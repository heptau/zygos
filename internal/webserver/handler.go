// Package webserver serves the Zygos window to a web browser: the embedded frontend, the Go
// facade as JSON-RPC (any exported method of the target, called with a JSON array of
// arguments) and the events of the app as server-sent events.
//
// There is deliberately no login: access is limited by the address ranges the user allows
// (see Server). Because a browser on another site could otherwise make the user's browser call
// the facade, the handler also refuses
//   - calls without the custom header the page's own shim sends (a cross-site request cannot
//     add it without a CORS preflight, which is never granted),
//   - requests whose Origin is not the host that was asked,
//   - requests whose Host is a public DNS name (DNS rebinding): only IP addresses, "localhost",
//     single-label names and typical local suffixes pass.
package webserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"strings"
	"sync"
)

const (
	pathPrefix = "/_zygos/"
	headerName = "X-Zygos-Web"
)

// Config of a handler.
type Config struct {
	// Target is the facade; its exported methods are the RPC.
	Target any
	// Assets is the frontend (index.html at the root).
	Assets fs.FS
	// Blocked are method names that make no sense from a browser (they open native dialogs of the
	// host or change what only the person at the computer may change).
	Blocked []string
	// Write are the methods that change data or settings. They are refused when ReadOnly is set.
	Write []string
	// ReadOnly refuses the Write methods and tells the page (window.__zygosReadOnly) to hide its editing controls.
	ReadOnly bool
	// Events is where the app publishes events for the browsers.
	Events *Broker
	// NoCache turns browser caching off (development).
	NoCache bool
	// Desktop makes the page behave as the desktop window, not as a remote browser (the development
	// server stands in for the app, so the settings that need the computer's dialogs stay visible).
	Desktop bool
}

// NewHandler builds the handler.
func NewHandler(cfg Config) http.Handler {
	blocked := map[string]bool{}
	for _, n := range cfg.Blocked {
		blocked[n] = true
	}
	write := map[string]bool{}
	if cfg.ReadOnly {
		for _, n := range cfg.Write {
			write[n] = true
		}
	}
	files := http.FileServer(http.FS(cfg.Assets))
	mux := http.NewServeMux()
	mux.HandleFunc(pathPrefix+"shim.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		w.Header().Set("Cache-Control", "no-store")
		js := shim
		if cfg.Desktop {
			js = strings.Replace(js, "window.__zygosWeb = true;", "", 1)
		}
		if cfg.ReadOnly {
			js = strings.Replace(js, "window.__zygosWeb = true;", "window.__zygosWeb = true; window.__zygosReadOnly = true;", 1)
		}
		io.WriteString(w, js)
	})
	mux.HandleFunc(pathPrefix+"events", func(w http.ResponseWriter, r *http.Request) {
		if cfg.Events == nil {
			http.NotFound(w, r)
			return
		}
		cfg.Events.serve(w, r)
	})
	mux.HandleFunc(pathPrefix+"rpc/", func(w http.ResponseWriter, r *http.Request) {
		rpc(cfg.Target, blocked, write, w, r)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if cfg.NoCache {
			w.Header().Set("Cache-Control", "no-store")
		}
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			raw, err := fs.ReadFile(cfg.Assets, "index.html")
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			raw = bytes.Replace(raw, []byte("</head>"), []byte(`<script src="`+pathPrefix+`shim.js"></script></head>`), 1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(raw)
			return
		}
		files.ServeHTTP(w, r)
	})
	return guard(mux)
}

// guard applies the Host and Origin checks to every request.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostAllowed(r.Host) {
			http.Error(w, "forbidden: unknown host name", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" {
			u, err := url.Parse(o)
			if err != nil || !strings.EqualFold(u.Host, r.Host) {
				http.Error(w, "forbidden: cross-site request", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// hostAllowed accepts the Host header values a browser on the local network sends: IP
// addresses, localhost, names without a dot and typical local domains; never a public name.
func hostAllowed(host string) bool {
	h := host
	if hh, _, err := net.SplitHostPort(host); err == nil {
		h = hh
	}
	h = strings.TrimSuffix(strings.Trim(strings.ToLower(h), "[]"), ".")
	if h == "" {
		return false
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return true
	}
	if h == "localhost" || !strings.Contains(h, ".") {
		return true
	}
	for _, s := range []string{".local", ".lan", ".home", ".home.arpa", ".internal", ".localdomain", ".localhost"} {
		if strings.HasSuffix(h, s) {
			return true
		}
	}
	return false
}

func rpc(target any, blocked, write map[string]bool, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost || r.Header.Get(headerName) != "1" {
		http.Error(w, "forbidden: not a call from the Zygos page", http.StatusForbidden)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, pathPrefix+"rpc/")
	if blocked[name] {
		http.Error(w, "unsupported: not available in the web interface", http.StatusForbidden)
		return
	}
	if write[name] {
		http.Error(w, "read_only: the web interface is read-only", http.StatusForbidden)
		return
	}
	m := reflect.ValueOf(target).MethodByName(name)
	if !m.IsValid() {
		http.Error(w, "not_found: no such method "+name, http.StatusNotFound)
		return
	}
	var raw []json.RawMessage
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<20))
	if err != nil {
		http.Error(w, "invalid: "+err.Error(), http.StatusBadRequest)
		return
	}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &raw); err != nil {
			http.Error(w, "invalid: "+err.Error(), http.StatusBadRequest)
			return
		}
	}
	mt := m.Type()
	if len(raw) != mt.NumIn() {
		http.Error(w, fmt.Sprintf("invalid: %s takes %d arguments, got %d", name, mt.NumIn(), len(raw)), http.StatusBadRequest)
		return
	}
	args := make([]reflect.Value, mt.NumIn())
	for i := range args {
		p := reflect.New(mt.In(i))
		if err := json.Unmarshal(raw[i], p.Interface()); err != nil {
			http.Error(w, fmt.Sprintf("invalid: argument %d: %v", i+1, err), http.StatusBadRequest)
			return
		}
		args[i] = p.Elem()
	}
	errType := reflect.TypeOf((*error)(nil)).Elem()
	var result any
	for _, v := range m.Call(args) {
		if v.Type().Implements(errType) {
			if e, ok := v.Interface().(error); ok && e != nil {
				http.Error(w, e.Error(), http.StatusInternalServerError)
				return
			}
			continue
		}
		result = v.Interface()
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

// Broker fans the events of the app out to the connected browsers.
type Broker struct {
	mu   sync.Mutex
	subs map[chan []byte]struct{}
}

// NewBroker creates an empty broker.
func NewBroker() *Broker { return &Broker{subs: map[chan []byte]struct{}{}} }

// Publish sends an event to every browser; a slow browser misses events instead of blocking the app.
func (b *Broker) Publish(event string, data any) {
	payload, err := json.Marshal(map[string]any{"event": event, "data": data})
	if err != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for c := range b.subs {
		select {
		case c <- payload:
		default:
		}
	}
}

func (b *Broker) serve(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no streaming", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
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

// The browser-side stand-in for the Wails runtime: window.go.api.API.* over fetch, EventsOn over SSE.
// ?static: no event stream (a headless screenshot would wait for it forever).
const shim = `
(() => {
  const listeners = {};
  window.__zygosWeb = true;
  if (!new URLSearchParams(location.search).has("static")) {
    const es = new EventSource("` + pathPrefix + `events");
    es.onmessage = (m) => { const { event, data } = JSON.parse(m.data); (listeners[event] || []).forEach((cb) => cb(data)); };
  }
  window.runtime = {
    EventsOn: (name, cb) => { (listeners[name] ||= []).push(cb); },
    BrowserOpenURL: (url) => window.open(url, "_blank", "noopener"),
  };
  window.go = { api: { API: new Proxy({}, { get: (_, name) => async (...args) => {
    const r = await fetch("` + pathPrefix + `rpc/" + name, { method: "POST", headers: { "` + headerName + `": "1" }, body: JSON.stringify(args) });
    const text = await r.text();
    if (!r.ok) throw text.trim();
    return text ? JSON.parse(text) : null;
  } }) } };
})();
`
