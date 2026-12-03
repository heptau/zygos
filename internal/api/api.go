// Package api is what the GUI calls: one flat set of methods over the
// database, the matcher, the importer, the exporter and the scanner. It knows
// nothing of Wails (the window system reaches it through Host), so it can be
// tested and also served to the frontend by the development server.
//
// Every exported method is callable from JavaScript (window.go.api.API.X);
// arguments and results are plain JSON-friendly values and errors become
// rejected promises. Methods that change data call changed(), which tells the
// exporter and the frontend (event "data:changed") to refresh.
package api

import (
	"context"
	"errors"
	"github.com/heptau/zygos/internal/device"
	"time"

	"github.com/heptau/zygos/internal/backup"
	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/exporter"
	"github.com/heptau/zygos/internal/matcher"
	"github.com/heptau/zygos/internal/store"
)

// ErrCancelled is returned by a Host when the user dismissed a dialog.
var ErrCancelled = errors.New("api: cancelled")

// Host is what the surrounding application provides: events to the frontend
// and native dialogs.
type Host interface {
	// Emit sends an event to the frontend.
	Emit(event string, data any)
	// PickFolder asks for a folder. The bookmark is macOS' security-scoped
	// bookmark (nil elsewhere). ErrCancelled if dismissed.
	PickFolder(title string) (path string, bookmark []byte, err error)
	// SaveFile asks where to save a file. ErrCancelled if dismissed.
	SaveFile(title, defaultName string) (path string, err error)
	// OpenFile asks for a file to read. ErrCancelled if dismissed.
	OpenFile(title string) (path string, err error)
}

// Config of an API.
type Config struct {
	Store    *store.Store
	Exporter *exporter.Exporter // may be nil
	Monitor  *ble.Monitor       // may be nil
	Host     Host
	Shell    Shell            // may be nil
	Web      WebHost          // the web server; may be nil
	Backups  *backup.Backuper // may be nil
	Registry *device.Registry // the scale drivers (settings of keyed scales); may be nil
	Location *time.Location   // zone of times shown and typed; nil = local
	Version  string
	DataDir  string
	Sandbox  bool
	// Executable is the path of the program, for the MCP configuration; empty = os.Executable().
	Executable string
	Now        func() time.Time // tests
}

// API is the GUI's facade.
type API struct {
	st   *store.Store
	exp  *exporter.Exporter
	mon  *ble.Monitor
	host Host
	loc  *time.Location
	cfg  Config
	now  func() time.Time
}

// New creates the facade.
func New(cfg Config) *API {
	a := &API{st: cfg.Store, exp: cfg.Exporter, mon: cfg.Monitor, host: cfg.Host, loc: cfg.Location, cfg: cfg, now: cfg.Now}
	if a.loc == nil {
		a.loc = time.Local
	}
	if a.now == nil {
		a.now = time.Now
	}
	return a
}

func ctx() context.Context { return context.Background() }

// changed tells the exporter and the frontend that data changed.
func (a *API) changed(kinds ...string) {
	if a.exp != nil {
		a.exp.Notify()
	}
	if a.host != nil {
		a.host.Emit("data:changed", kinds)
	}
}

// matcherConfig reads the matcher tuning from the settings.
func (a *API) matcherConfig() matcher.Config { return matcher.ConfigFromStore(ctx(), a.st) }

// ScannerStatus is the state of the Bluetooth scanner and the devices heard.
func (a *API) ScannerStatus() ble.Status {
	if a.mon == nil {
		return ble.Status{State: ble.StateStarting, Devices: []ble.Seen{}}
	}
	return a.mon.Snapshot(200)
}
