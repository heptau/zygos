package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/heptau/zygos/internal/api"
	"github.com/heptau/zygos/internal/backup"
	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
	"github.com/heptau/zygos/internal/device/drivers"
	"github.com/heptau/zygos/internal/exporter"
	"github.com/heptau/zygos/internal/matcher"
	"github.com/heptau/zygos/internal/pipeline"
	"github.com/heptau/zygos/internal/platform"
	"github.com/heptau/zygos/internal/store"
	"github.com/heptau/zygos/internal/webserver"
)

// scaleDrivers are the drivers of all supported scales.
func scaleDrivers() *device.Registry { return drivers.All() }

var version = "0.1.0"

// app owns the long-lived parts of the GUI process: the database, the
// exporter, the scanner and the facade the frontend calls.
type app struct {
	ctx      context.Context
	cancel   context.CancelFunc
	store    *store.Store
	monitor  *ble.Monitor
	exporter *exporter.Exporter
	pipeline *pipeline.Pipeline
	api      *api.API
	host     *host
	shell    *shell
	backups  *backup.Backuper
	web      *webserver.Server
}

// newApp opens the database and builds everything that does not need the window yet.
func newApp(dataDirOverride string) (*app, error) {
	dir, err := platform.DataDir(dataDirOverride)
	if err != nil {
		return nil, err
	}
	st, err := store.Open(platform.DBPath(dir))
	if err != nil {
		return nil, err
	}
	a := &app{store: st, monitor: ble.NewMonitor(), host: &host{}}
	a.shell = newShell(st)
	frontend, err := fs.Sub(assets, "frontend")
	if err != nil {
		return nil, err
	}
	a.web = webserver.NewServer(frontend, api.WebPolicy())
	a.host.tap = func(event string, data any) {
		a.shell.onEvent(event, data)
		a.web.Publish(event, data) // browsers connected to the web server get the same events
	}
	a.exporter = exporter.New(exporter.Config{Store: st, Open: exporter.FolderOpener(st), OnSync: func(rep exporter.Report, err error) {
		if err != nil {
			fmt.Fprintln(os.Stderr, "zygos: export:", err)
		}
		for _, e := range rep.Errors {
			fmt.Fprintln(os.Stderr, "zygos: export:", e)
		}
		a.host.Emit("export:synced", map[string]any{"written": len(rep.Written), "errors": rep.Errors})
	}})
	registry := scaleDrivers()
	a.pipeline = pipeline.New(pipeline.Config{
		Store: st, Registry: registry, Connector: ble.NewConnector(),
		Matcher: func() matcher.Config { return matcher.ConfigFromStore(context.Background(), st) },
		Emit:    a.host.Emit,
		Changed: func(kinds ...string) {
			a.exporter.Notify()
			a.host.Emit("data:changed", kinds)
		},
		Logf: func(format string, args ...any) { fmt.Fprintf(os.Stderr, "zygos: "+format+"\n", args...) },
	})
	a.monitor.Annotate = a.pipeline.Annotate
	a.backups = backup.New(backup.Config{Store: st, Open: backup.Folder(st).Opener(), OnDone: func(path string, err error) {
		if err != nil {
			fmt.Fprintln(os.Stderr, "zygos: backup:", err)
		}
	}})
	cfg := api.Config{Store: st, Exporter: a.exporter, Monitor: a.monitor, Host: a.host, Registry: registry,
		Version: version, DataDir: dir, Sandbox: platform.Sandboxed(), Backups: a.backups, Web: a.web}
	if platform.ShellSupported() {
		cfg.Shell = loginItem{}
	}
	a.api = api.New(cfg)
	a.web.SetTarget(a.api)
	return a, nil
}

// startup runs when the window exists: it starts the background work.
func (a *app) startup(ctx context.Context) {
	ctx, a.cancel = context.WithCancel(ctx)
	a.ctx = ctx
	a.host.ctx = ctx
	h := a.monitor.Handler()
	monitorAdv := h.OnAdv
	h.OnAdv = func(adv ble.Advertisement) { // the same packets feed the diagnostics and the scale pipeline
		monitorAdv(adv)
		a.pipeline.Handle(adv)
	}
	go ble.Run(ctx, h)
	go a.pipeline.Run(ctx)
	go a.exporter.Run(ctx)
	go a.backups.Run(ctx)
	if err := api.StartWebServer(a.api); err != nil {
		fmt.Fprintln(os.Stderr, "zygos: web server:", err)
	}
	go a.publishStatus(ctx)
	a.shell.start(ctx)
}

func (a *app) shutdown(context.Context) {
	a.shell.stop()
	a.web.Close()
	if a.cancel != nil {
		a.cancel()
	}
	_ = a.store.Close()
}

// publishStatus sends the scanner status to the frontend twice a second.
func (a *app) publishStatus(ctx context.Context) {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.host.Emit("scanner:status", a.api.ScannerStatus())
		}
	}
}

// host connects the facade to the Wails window: events and native dialogs.
type host struct {
	ctx context.Context
	tap func(event string, data any) // sees every event too (menu bar, notifications)
}

func (h *host) Emit(event string, data any) {
	if h.tap != nil {
		h.tap(event, data)
	}
	if h.ctx != nil {
		wruntime.EventsEmit(h.ctx, event, data)
	}
}

func (h *host) PickFolder(title string) (string, []byte, error) {
	if title == "" {
		title = "Zygos"
	}
	path, bookmark, err := platform.PickFolder(title)
	switch {
	case errors.Is(err, platform.ErrCancelled):
		return "", nil, api.ErrCancelled
	case errors.Is(err, platform.ErrPickUnsupported):
		path, err = wruntime.OpenDirectoryDialog(h.ctx, wruntime.OpenDialogOptions{Title: title, CanCreateDirectories: true})
		if err == nil && path == "" {
			err = api.ErrCancelled
		}
		return path, nil, err
	}
	return path, bookmark, err
}

func (h *host) SaveFile(title, defaultName string) (string, error) {
	path, err := wruntime.SaveFileDialog(h.ctx, wruntime.SaveDialogOptions{Title: title, DefaultFilename: defaultName})
	if err == nil && path == "" {
		err = api.ErrCancelled
	}
	return path, err
}

func (h *host) OpenFile(title string) (string, error) {
	path, err := wruntime.OpenFileDialog(h.ctx, wruntime.OpenDialogOptions{Title: title})
	if err == nil && path == "" {
		err = api.ErrCancelled
	}
	return path, err
}
