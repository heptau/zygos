package api

import (
	"errors"
	"reflect"
	"testing"

	"github.com/heptau/zygos/internal/webserver"
)

type fakeWeb struct {
	got webserver.Settings
	err error
	st  webserver.Status
}

func (f *fakeWeb) Apply(s webserver.Settings) error { f.got = s; return f.err }
func (f *fakeWeb) Status() webserver.Status         { return f.st }

func TestWebServerSettings(t *testing.T) {
	base, _, st := newAPI(t)
	web := &fakeWeb{}
	cfg := base.cfg
	cfg.Web = web
	a := New(cfg)
	d := ok(a.WebServer())
	if !d.Supported || d.Enabled || d.Port != webserver.DefaultPort || d.Allow != webserver.DefaultAllow || !d.ReadOnly {
		t.Errorf("defaults: %+v", d)
	}
	web.st = webserver.Status{Running: true, URLs: []string{"http://localhost:9000"}}
	d = ok(a.SetWebServer(true, 9000, "192.168.1.0/24\n10.0.0.5", false))
	if !d.Enabled || d.Port != 9000 || !d.Running || len(web.got.Allow) != 2 || !web.got.Enabled || d.ReadOnly || web.got.ReadOnly {
		t.Errorf("after set: %+v applied %+v", d, web.got)
	}
	web.got = webserver.Settings{}
	if err := StartWebServer(a); err != nil || web.got.Port != 9000 || !web.got.Enabled {
		t.Errorf("startup applies the stored settings: %v %+v", err, web.got)
	}
	for _, bad := range []struct {
		port  int
		allow string
	}{{80, "10.0.0.0/8"}, {70000, "10.0.0.0/8"}, {9000, ""}, {9000, "nonsense"}} {
		if _, err := a.SetWebServer(true, bad.port, bad.allow, true); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	web.err = errors.New("address already in use")
	web.st = webserver.Status{Error: "address already in use"}
	if d, err := a.SetWebServer(true, 9000, "10.0.0.0/8", true); err != nil || d.Error == "" || d.Running {
		t.Errorf("taken port: %+v %v", d, err)
	}
	cfg.Web = nil
	if _, err := New(cfg).SetWebServer(true, 9000, "10.0.0.0/8", true); err == nil {
		t.Error("no web host: want an error")
	}
	_ = st
}

func TestWebBlockedMethodsExist(t *testing.T) {
	typ := reflect.TypeOf(&API{})
	for _, name := range WebBlocked {
		if _, found := typ.MethodByName(name); !found {
			t.Errorf("WebBlocked names %q, which is not a method", name)
		}
	}
}

// Every exported method of the facade is either refused to browsers, a write (refused in read-only mode)
// or a read. A new method must be put into one of the lists, otherwise this test fails: a forgotten write
// method would be open in read-only mode.
func TestEveryMethodIsClassifiedForTheWeb(t *testing.T) {
	read := map[string]bool{}
	for _, n := range []string{
		"ScannerStatus", "ImportSchema", "Overview", "MeasurementTags", "Unassigned", "QueueSize", "People", "SuggestSlug",
		"Heights", "HeightOn", "Bootstrap", "Settings", "McpConfig", "Scales", "PreviewImport",
		"SetTheme", "SetShowEmpty", "SetLanguage", // display preferences, allowed in read-only mode
	} {
		read[n] = true
	}
	listed := map[string]string{}
	for _, n := range WebBlocked {
		listed[n] = "WebBlocked"
	}
	for _, n := range WebWrite {
		if listed[n] != "" {
			t.Errorf("%s is in both %s and WebWrite", n, listed[n])
		}
		listed[n] = "WebWrite"
	}
	typ := reflect.TypeOf(&API{})
	for i := 0; i < typ.NumMethod(); i++ {
		name := typ.Method(i).Name
		switch {
		case listed[name] == "" && !read[name]:
			t.Errorf("%s is not classified: add it to WebBlocked, WebWrite or the read list of this test", name)
		case listed[name] != "" && read[name]:
			t.Errorf("%s is both %s and read", name, listed[name])
		}
	}
	for n := range read {
		if _, ok := typ.MethodByName(n); !ok {
			t.Errorf("read list names %q, which is not a method", n)
		}
	}
	for _, n := range WebWrite {
		if _, ok := typ.MethodByName(n); !ok {
			t.Errorf("WebWrite names %q, which is not a method", n)
		}
	}
}
