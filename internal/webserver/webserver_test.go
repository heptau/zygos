package webserver

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"testing/fstest"
)

type target struct{ calls int }

func (t *target) Add(a, b int) (int, error) { t.calls++; return a + b, nil }
func (t *target) Fail() error               { return errors.New("invalid: nope") }
func (t *target) Dialog() (string, error)   { return "x", nil }
func (t *target) Delete() error             { t.calls++; return nil }

func handler(t *testing.T) (http.Handler, *target) { return handlerWith(t, false) }

func handlerWith(t *testing.T, readOnly bool) (http.Handler, *target) {
	tg := &target{}
	assets := fstest.MapFS{"index.html": {Data: []byte("<html><head></head><body>hi</body></html>")}, "app.js": {Data: []byte("1")}}
	return NewHandler(Config{Target: tg, Assets: assets, Blocked: []string{"Dialog"}, Write: []string{"Delete"}, ReadOnly: readOnly, Events: NewBroker()}), tg
}

func call(h http.Handler, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "192.168.1.5:8787"
	r.Header.Set(headerName, "1")
	for k, v := range hdr {
		if v == "" {
			r.Header.Del(k)
		} else {
			r.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestRPC(t *testing.T) {
	h, tg := handler(t)
	w := call(h, "POST", "/_zygos/rpc/Add", "[2,3]", nil)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "5" {
		t.Fatalf("Add: %d %q", w.Code, w.Body)
	}
	if w := call(h, "POST", "/_zygos/rpc/Fail", "[]", nil); w.Code != 500 || !strings.HasPrefix(w.Body.String(), "invalid: nope") {
		t.Errorf("Fail: %d %q", w.Code, w.Body)
	}
	if w := call(h, "POST", "/_zygos/rpc/Add", "[1]", nil); w.Code != 400 {
		t.Errorf("wrong arity: %d", w.Code)
	}
	if w := call(h, "POST", "/_zygos/rpc/Nope", "[]", nil); w.Code != 404 {
		t.Errorf("unknown method: %d", w.Code)
	}
	if w := call(h, "POST", "/_zygos/rpc/Dialog", "[]", nil); w.Code != 403 {
		t.Errorf("blocked method: %d", w.Code)
	}
	if tg.calls != 1 {
		t.Errorf("calls %d", tg.calls)
	}
}

func TestReadOnlyRefusesWriteMethods(t *testing.T) {
	h, tg := handlerWith(t, true)
	if w := call(h, "POST", "/_zygos/rpc/Delete", "[]", nil); w.Code != 403 || !strings.HasPrefix(w.Body.String(), "read_only:") {
		t.Errorf("write in read-only mode: %d %q", w.Code, w.Body)
	}
	if w := call(h, "POST", "/_zygos/rpc/Add", "[1,2]", nil); w.Code != 200 {
		t.Errorf("read in read-only mode: %d", w.Code)
	}
	if tg.calls != 1 {
		t.Errorf("calls %d", tg.calls)
	}
	if w := call(h, "GET", "/_zygos/shim.js", "", nil); !strings.Contains(w.Body.String(), "__zygosReadOnly = true") {
		t.Error("the page is not told it is read-only")
	}
	full, tg2 := handlerWith(t, false)
	if w := call(full, "POST", "/_zygos/rpc/Delete", "[]", nil); w.Code != 200 || tg2.calls != 1 {
		t.Errorf("write in full mode: %d", w.Code)
	}
	if w := call(full, "GET", "/_zygos/shim.js", "", nil); strings.Contains(w.Body.String(), "__zygosReadOnly") {
		t.Error("a full-control page must not be read-only")
	}
}

func TestCrossSiteRequestsAreRefused(t *testing.T) {
	h, tg := handler(t)
	for name, hdr := range map[string]map[string]string{
		"no custom header": {headerName: ""},
		"foreign origin":   {"Origin": "https://evil.example"},
	} {
		if w := call(h, "POST", "/_zygos/rpc/Add", "[1,1]", hdr); w.Code != 403 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	if w := call(h, "GET", "/_zygos/rpc/Add", "", nil); w.Code != 403 {
		t.Errorf("GET: %d", w.Code)
	}
	if w := call(h, "POST", "/_zygos/rpc/Add", "[1,1]", map[string]string{"Origin": "http://192.168.1.5:8787"}); w.Code != 200 {
		t.Errorf("same origin: %d", w.Code)
	}
	if tg.calls != 1 {
		t.Errorf("only the same-origin call may run, got %d", tg.calls)
	}
}

func TestHostAllowed(t *testing.T) {
	for host, want := range map[string]bool{
		"192.168.1.5:8787": true, "[fe80::1]:8787": true, "localhost:8787": true, "mac:8787": true, "mac.local": true,
		"nas.home.arpa": true, "evil.example.com": false, "attacker.net:80": false, "": false,
	} {
		if got := hostAllowed(host); got != want {
			t.Errorf("hostAllowed(%q) = %v", host, got)
		}
	}
	h, _ := handler(t)
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "rebind.evil.example"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("rebinding: %d", w.Code)
	}
}

func TestIndexGetsTheShim(t *testing.T) {
	h, _ := handler(t)
	w := call(h, "GET", "/", "", nil)
	if !strings.Contains(w.Body.String(), `<script src="/_zygos/shim.js"></script></head>`) {
		t.Errorf("index: %q", w.Body)
	}
	if w := call(h, "GET", "/app.js", "", nil); w.Code != 200 || w.Body.String() != "1" {
		t.Errorf("asset: %d", w.Code)
	}
}

func TestParseAllow(t *testing.T) {
	got, err := ParseAllow("192.168.1.0/24, 10.1.2.3\n::1")
	if err != nil || len(got) != 3 || got[1].String() != "10.1.2.3/32" || got[2].String() != "::1/128" {
		t.Fatalf("%v %v", got, err)
	}
	if p, _ := ParseAllow("192.168.1.77/24"); p[0].String() != "192.168.1.0/24" {
		t.Errorf("not masked: %v", p)
	}
	for _, bad := range []string{"", "  ", "192.168.1.0/33", "hello", "10.0.0.0/8 nope"} {
		if _, err := ParseAllow(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	def, err := ParseAllow(DefaultAllow)
	if err != nil || !Allowed(netip.MustParseAddr("::ffff:192.168.0.9"), def) || Allowed(netip.MustParseAddr("8.8.8.8"), def) {
		t.Errorf("default ranges: %v", err)
	}
}

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestServerFiltersAddresses(t *testing.T) {
	s := NewServer(fstest.MapFS{"index.html": {Data: []byte("<head></head>")}}, Policy{})
	s.SetTarget(&target{})
	defer s.Close()
	port := freePort(t)
	allow, _ := ParseAllow("127.0.0.0/8")
	if err := s.Apply(Settings{Enabled: true, Port: port, Allow: allow}); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); !st.Running || len(st.URLs) == 0 || st.URLs[0] != fmt.Sprintf("http://localhost:%d", port) {
		t.Errorf("status %+v", st)
	}
	get := func() (int, error) {
		c := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
		r, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/", port))
		if err != nil {
			return 0, err
		}
		defer r.Body.Close()
		io.Copy(io.Discard, r.Body)
		return r.StatusCode, nil
	}
	if code, err := get(); err != nil || code != 200 {
		t.Fatalf("allowed: %d %v", code, err)
	}
	other, _ := ParseAllow("10.0.0.0/8") // loopback no longer inside
	if err := s.Apply(Settings{Enabled: true, Port: port, Allow: other}); err != nil {
		t.Fatal(err)
	}
	if _, err := get(); err == nil {
		t.Error("a connection from outside the ranges was served")
	}
	if err := s.Apply(Settings{Enabled: false}); err != nil || s.Status().Running {
		t.Errorf("stop: %v %+v", err, s.Status())
	}
}

func TestServerReportsATakenPort(t *testing.T) {
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := NewServer(fstest.MapFS{}, Policy{})
	allow, _ := ParseAllow("127.0.0.0/8")
	if err := s.Apply(Settings{Enabled: true, Port: l.Addr().(*net.TCPAddr).Port, Allow: allow}); err == nil || s.Status().Error == "" || s.Status().Running {
		t.Errorf("err %v status %+v", err, s.Status())
	}
}
