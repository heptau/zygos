package main

import (
	"context"
	"strconv"
	"strings"
	"sync"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/heptau/zygos/internal/api"
	"github.com/heptau/zygos/internal/i18n"
	"github.com/heptau/zygos/internal/pipeline"
	"github.com/heptau/zygos/internal/platform"
	"github.com/heptau/zygos/internal/store"
)

// loginItem lets the settings view control "start at login".
type loginItem struct{}

func (loginItem) LaunchAtLogin() (bool, bool)    { return platform.LaunchAtLogin() }
func (loginItem) SetLaunchAtLogin(on bool) error { return platform.SetLaunchAtLogin(on) }

// shell is the part of the app that lives outside the window: the menu bar
// item and the system notifications. Closing the window hides it, the scanner
// keeps running, and this is how the user notices that something was recorded.
type shell struct {
	st *store.Store

	mu  sync.Mutex
	ctx context.Context
}

func newShell(st *store.Store) *shell { return &shell{st: st} }

// language is the language of the native texts: the stored choice, or for
// "auto" the first system language the frontend reported that we translate.
func (s *shell) language() string {
	pref, _ := s.st.SettingString(context.Background(), i18n.SettingKey, i18n.Auto)
	sys, _ := s.st.SettingString(context.Background(), api.SettingSystemLanguages, "")
	var langs []string
	if sys != "" {
		langs = strings.Split(sys, ",")
	}
	return i18n.Resolve(pref, langs...)
}

// trayWanted: the menu bar icon is on unless switched off in the settings.
func (s *shell) trayWanted() bool {
	v, err := s.st.SettingString(context.Background(), api.SettingMenuBar, "on")
	return err != nil || v != "off"
}

func (s *shell) enabled() bool {
	v, err := s.st.SettingString(context.Background(), api.SettingNotifications, "on")
	return err != nil || v != "off"
}

// start puts Zygos in the menu bar (where that exists).
func (s *shell) start(ctx context.Context) {
	if !platform.ShellSupported() {
		return
	}
	s.mu.Lock()
	s.ctx = ctx
	s.mu.Unlock()
	if s.trayWanted() {
		s.buildTray()
		s.refreshStatus()
	}
}

func (s *shell) stop() {
	if platform.ShellSupported() {
		platform.StopTray()
	}
}

func (s *shell) buildTray() {
	lang := s.language()
	platform.StartTray(platform.Tray{
		OpenLabel: i18n.T(lang, "tray.open"),
		QuitLabel: i18n.T(lang, "tray.quit"),
		OnOpen:    s.showWindow,
		OnQuit: func() {
			s.mu.Lock()
			ctx := s.ctx
			s.mu.Unlock()
			if ctx != nil {
				wruntime.Quit(ctx)
			}
		},
	})
}

func (s *shell) showWindow() {
	s.mu.Lock()
	ctx := s.ctx
	s.mu.Unlock()
	if ctx == nil {
		return
	}
	wruntime.Show(ctx)
	wruntime.WindowUnminimise(ctx)
	wruntime.WindowShow(ctx)
}

// refreshStatus writes the number of measurements waiting for an owner into the menu.
func (s *shell) refreshStatus() {
	if !platform.ShellSupported() {
		return
	}
	counts, err := s.st.CountByStatus(context.Background())
	n := counts[store.StatusUnassigned]
	if err != nil || n == 0 {
		platform.SetTrayStatus("")
		return
	}
	platform.SetTrayStatus(i18n.Tn(s.language(), "tray.unassigned", n))
}

func weightText(lang string, kg float64) string {
	v := strconv.FormatFloat(kg, 'f', 1, 64)
	if lang != "en" { // every other supported language writes a decimal comma
		v = strings.Replace(v, ".", ",", 1)
	}
	return v
}

// onEvent is called for every event the app emits to the frontend.
func (s *shell) onEvent(event string, data any) {
	if !platform.ShellSupported() {
		return
	}
	switch event {
	case "data:changed", "measurement:new":
		go s.refreshStatus()
	case "language:changed":
		go func() {
			if s.trayWanted() {
				s.buildTray()
				s.refreshStatus()
			}
		}()
	case "menubar:changed":
		go func() {
			if s.trayWanted() {
				s.buildTray()
				s.refreshStatus()
			} else {
				platform.StopTray()
			}
		}()
	}
	if !s.enabled() {
		return
	}
	lang := s.language()
	switch e := data.(type) {
	case pipeline.MeasurementEvent:
		if event != pipeline.EventMeasurement {
			return
		}
		w := weightText(lang, e.WeightKg)
		if e.PersonName != "" {
			platform.Notify("Zygos", i18n.T(lang, "measurement.new", "weight", w, "who", e.PersonName))
		} else {
			platform.Notify("Zygos", i18n.T(lang, "measurement.new_unassigned", "weight", w))
		}
	case pipeline.ScaleEvent:
		switch event {
		case pipeline.EventScaleFound:
			platform.Notify("Zygos", i18n.T(lang, "scale.found", "name", e.Name))
		case pipeline.EventPendingWeighing:
			platform.Notify("Zygos", i18n.T(lang, "scale.pending_weighing", "weight", weightText(lang, e.WeightKg), "name", e.Name))
		}
	}
}
