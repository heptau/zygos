package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/heptau/zygos/internal/backup"
	"github.com/heptau/zygos/internal/exporter"
	"github.com/heptau/zygos/internal/i18n"
	"github.com/heptau/zygos/internal/matcher"
	"github.com/heptau/zygos/internal/platform"
)

// BootstrapDTO is what the frontend needs at startup.
type BootstrapDTO struct {
	Language     string          `json:"language"`      // the language in effect
	LanguagePref string          `json:"language_pref"` // "auto" or a language code
	Languages    []i18n.Language `json:"languages"`
	Catalog      i18n.Catalog    `json:"catalog"`
	Version      string          `json:"version"`
	Sandboxed    bool            `json:"sandboxed"`
	Theme        string          `json:"theme"`      // auto, light or dark
	ShowEmpty    bool            `json:"show_empty"` // show items without data
	DataDir      string          `json:"data_dir"`
}

func (a *API) bootstrap(systemLangs []string) (BootstrapDTO, error) {
	pref, err := a.st.SettingString(ctx(), i18n.SettingKey, i18n.Auto)
	if err != nil {
		return BootstrapDTO{}, fail(err)
	}
	a.rememberSystemLanguages(systemLangs)
	lang := i18n.Resolve(pref, systemLangs...)
	return BootstrapDTO{Language: lang, LanguagePref: pref, Languages: i18n.Languages, Catalog: i18n.CatalogFor(lang),
		Version: a.cfg.Version, Sandboxed: a.cfg.Sandbox, DataDir: a.cfg.DataDir, Theme: a.theme(), ShowEmpty: a.showEmpty()}, nil
}

// Bootstrap returns the language, its catalog and basic facts. systemLangs
// are the system's preferred languages (navigator.languages), used when the
// preference is "auto".
func (a *API) Bootstrap(systemLangs []string) (BootstrapDTO, error) { return a.bootstrap(systemLangs) }

// SetLanguage stores the language preference ("auto" or a code) and returns
// the new bootstrap data.
func (a *API) SetLanguage(pref string, systemLangs []string) (BootstrapDTO, error) {
	if pref != i18n.Auto && !i18n.IsSupported(pref) {
		return BootstrapDTO{}, userError("invalid", fmt.Sprintf("unknown language %q", pref))
	}
	if err := a.st.SetSettingString(ctx(), i18n.SettingKey, pref); err != nil {
		return BootstrapDTO{}, fail(err)
	}
	a.host.Emit("language:changed", pref)
	return a.bootstrap(systemLangs)
}

// SettingsDTO are the settings shown in the settings view.
type SettingsDTO struct {
	ExportFolder   string  `json:"export_folder"`
	ExportSet      bool    `json:"export_set"`
	AmbiguityGapKg float64 `json:"ambiguity_gap_kg"`
	Version        string  `json:"version"`
	DataDir        string  `json:"data_dir"`
	Sandboxed      bool    `json:"sandboxed"`

	ShellSupported bool `json:"shell_supported"` // menu bar, notifications and login item exist here
	Notifications  bool `json:"notifications"`
	MenuBar        bool `json:"menu_bar"` // the icon in the menu bar
	LaunchKnown    bool `json:"launch_known"`
	LaunchAtLogin  bool `json:"launch_at_login"`

	BackupSupported bool    `json:"backup_supported"`
	BackupSet       bool    `json:"backup_set"` // a folder is chosen, so a copy is made every day
	BackupFolder    string  `json:"backup_folder"`
	BackupCount     int     `json:"backup_count"`
	BackupLast      *string `json:"backup_last"` // file name of the newest copy

	Theme     string `json:"theme"`      // auto, light or dark
	ShowEmpty bool   `json:"show_empty"` // show items that have no data to show
}

// Settings returns the current settings.
func (a *API) Settings() (SettingsDTO, error) {
	dir, set, err := exporter.Folder(ctx(), a.st)
	if err != nil {
		return SettingsDTO{}, fail(err)
	}
	gap := a.matcherConfig().AmbiguityGapKg
	if gap == 0 {
		gap = 1.5
	}
	d := SettingsDTO{ExportFolder: dir, ExportSet: set, AmbiguityGapKg: gap, Version: a.cfg.Version, DataDir: a.cfg.DataDir, Sandboxed: a.cfg.Sandbox,
		ShellSupported: a.cfg.Shell != nil, Notifications: a.notificationsOn(), MenuBar: a.menuBarOn()}
	if a.cfg.Shell != nil {
		d.LaunchAtLogin, d.LaunchKnown = a.cfg.Shell.LaunchAtLogin()
	}
	if b := a.cfg.Backups; b != nil {
		d.BackupSupported = true
		d.BackupFolder, d.BackupSet, _ = backup.Folder(a.st).Get(ctx())
		if list, err := b.List(); err == nil {
			d.BackupCount = len(list)
			if len(list) > 0 {
				d.BackupLast = &list[0].Name
			}
		}
	}
	d.Theme, d.ShowEmpty = a.theme(), a.showEmpty()
	return d, nil
}

// SetMatcherGap sets the minimum distance (kg) the matched person must have
// from every other person for an automatic assignment.
func (a *API) SetMatcherGap(kg float64) (SettingsDTO, error) {
	if kg <= 0 || kg > 20 {
		return SettingsDTO{}, userError("invalid", "the distance must be between 0 and 20 kg")
	}
	if err := a.st.SetSettingString(ctx(), matcher.SettingGapKg, strconv.FormatFloat(kg, 'f', -1, 64)); err != nil {
		return SettingsDTO{}, fail(err)
	}
	return a.Settings()
}

// ChooseExportFolder lets the user pick the export folder and starts exporting
// into it. If the dialog is dismissed nothing changes.
func (a *API) ChooseExportFolder() (SettingsDTO, error) {
	path, bookmark, err := a.host.PickFolder("")
	if errors.Is(err, ErrCancelled) || errors.Is(err, platform.ErrCancelled) {
		return a.Settings()
	}
	if err != nil {
		return SettingsDTO{}, err
	}
	if err := exporter.SetFolder(ctx(), a.st, path, bookmark); err != nil {
		return SettingsDTO{}, fail(err)
	}
	a.changed("export")
	return a.Settings()
}

// ClearExportFolder switches exporting off (files already written stay).
func (a *API) ClearExportFolder() (SettingsDTO, error) {
	if err := exporter.ClearFolder(ctx(), a.st); err != nil {
		return SettingsDTO{}, fail(err)
	}
	return a.Settings()
}

// ExportReportDTO is the outcome of an export.
type ExportReportDTO struct {
	Disabled bool     `json:"disabled"`
	Written  []string `json:"written"`
	Removed  []string `json:"removed"`
	Errors   []string `json:"errors"`
}

// ExportNow rewrites every file in the export folder.
func (a *API) ExportNow() (ExportReportDTO, error) {
	if a.exp == nil {
		return ExportReportDTO{Disabled: true}, nil
	}
	rep, err := a.exp.ExportAll(ctx())
	if err != nil {
		var ae *Error
		if errors.As(err, &ae) {
			return ExportReportDTO{}, err
		}
		return ExportReportDTO{}, userError("folder_access", err.Error())
	}
	nz := func(s []string) []string {
		if s == nil {
			return []string{}
		}
		return s
	}
	return ExportReportDTO{Disabled: rep.Disabled, Written: nz(rep.Written), Removed: nz(rep.Removed), Errors: nz(rep.Errors)}, nil
}

// BackupDatabase asks where to save and writes a copy of the database there.
// It returns the path, or "" if the dialog was dismissed.
func (a *API) BackupDatabase() (string, error) {
	name := "zygos-" + a.now().In(a.loc).Format("2006-01-02") + ".db"
	path, err := a.host.SaveFile("", name)
	if errors.Is(err, ErrCancelled) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if err := a.st.Backup(ctx(), path); err != nil {
		return "", fail(err)
	}
	return path, nil
}

// McpConfigDTO is what an AI agent needs to start the Zygos MCP server.
type McpConfigDTO struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
	JSON    string   `json:"json"` // a ready-to-paste "mcpServers" configuration
}

// McpConfig returns the configuration for MCP clients (Claude Desktop, Claude
// Code, ...): the command is this very program started with "mcp".
func (a *API) McpConfig() (McpConfigDTO, error) {
	exe := a.cfg.Executable
	if exe == "" {
		p, err := os.Executable()
		if err != nil {
			return McpConfigDTO{}, err
		}
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			p = resolved
		}
		exe = p
	}
	cfg := map[string]any{"mcpServers": map[string]any{"zygos": map[string]any{"command": exe, "args": []string{"mcp"}}}}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return McpConfigDTO{}, err
	}
	return McpConfigDTO{Command: exe, Args: []string{"mcp"}, JSON: string(raw)}, nil
}
