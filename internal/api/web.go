package api

import (
	"strconv"
	"strings"

	"github.com/heptau/zygos/internal/webserver"
)

// Settings keys of the web server.
const (
	SettingWebEnabled = "web_enabled" // "on" or "off" (the default)
	SettingWebPort    = "web_port"
	SettingWebAllow   = "web_allow" // address ranges, see webserver.ParseAllow
)

// WebBlocked are the methods the web interface refuses: they open native dialogs on the computer
// that runs Zygos or change what only the person at that computer may change (the web server itself,
// folders, login item).
var WebBlocked = []string{
	"ChooseExportFolder", "ClearExportFolder", "ChooseBackupFolder", "ClearBackupFolder",
	"BackupDatabase", "ReadImportFile", "SetLaunchAtLogin", "WebServer", "SetWebServer",
}

// WebHost is the optional web server of the application. Nil in Config = not available here.
type WebHost interface {
	Apply(webserver.Settings) error
	Status() webserver.Status
}

// WebServerDTO is the web server section of the settings.
type WebServerDTO struct {
	Supported    bool     `json:"supported"`
	Enabled      bool     `json:"enabled"`
	Port         int      `json:"port"`
	Allow        string   `json:"allow"`
	DefaultAllow string   `json:"default_allow"`
	Running      bool     `json:"running"`
	Error        string   `json:"error"`
	URLs         []string `json:"urls"`
}

// webSettings reads the stored settings (defaults: off, port 8787, private networks).
func (a *API) webSettings() (webserver.Settings, string) {
	on, _ := a.st.SettingString(ctx(), SettingWebEnabled, "off")
	portText, _ := a.st.SettingString(ctx(), SettingWebPort, "")
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1024 || port > 65535 {
		port = webserver.DefaultPort
	}
	allowText, _ := a.st.SettingString(ctx(), SettingWebAllow, "")
	allow, err := webserver.ParseAllow(allowText)
	if err != nil {
		allowText = webserver.DefaultAllow
		allow, _ = webserver.ParseAllow(allowText)
	}
	return webserver.Settings{Enabled: on == "on", Port: port, Allow: allow}, allowText
}

func (a *API) webDTO() WebServerDTO {
	d := WebServerDTO{DefaultAllow: webserver.DefaultAllow}
	if a.cfg.Web == nil {
		return d
	}
	set, allowText := a.webSettings()
	st := a.cfg.Web.Status()
	d.Supported, d.Enabled, d.Port, d.Allow = true, set.Enabled, set.Port, allowText
	d.Running, d.Error, d.URLs = st.Running, st.Error, st.URLs
	return d
}

// WebServer returns the settings and state of the web server.
func (a *API) WebServer() (WebServerDTO, error) { return a.webDTO(), nil }

// SetWebServer saves the settings and applies them at once: on/off, the port (1024-65535) and the
// address ranges that may connect (one per line or separated by commas). A failure to listen
// (the port is taken) is reported in the result's Error and leaves the server stopped.
func (a *API) SetWebServer(enabled bool, port int, allow string) (WebServerDTO, error) {
	if a.cfg.Web == nil {
		return WebServerDTO{}, userError("unsupported", "the web server is not available")
	}
	if port < 1024 || port > 65535 {
		return WebServerDTO{}, userError("invalid", "the port must be between 1024 and 65535")
	}
	if _, err := webserver.ParseAllow(allow); err != nil {
		return WebServerDTO{}, userError("invalid", err.Error())
	}
	on := "off"
	if enabled {
		on = "on"
	}
	for k, v := range map[string]string{SettingWebEnabled: on, SettingWebPort: strconv.Itoa(port), SettingWebAllow: strings.TrimSpace(allow)} {
		if err := a.st.SetSettingString(ctx(), k, v); err != nil {
			return WebServerDTO{}, fail(err)
		}
	}
	_ = a.applyWeb() // a failure shows in the status
	return a.webDTO(), nil
}

func (a *API) applyWeb() error {
	set, _ := a.webSettings()
	return a.cfg.Web.Apply(set)
}

// StartWebServer starts the web server if the settings say so; the application calls it at startup.
// (A function, not a method, so that it is not part of what the frontend can call.)
func StartWebServer(a *API) error {
	if a.cfg.Web == nil {
		return nil
	}
	return a.applyWeb()
}
