package api

import "strings"

// Settings keys shared with the application shell.
const (
	// SettingNotifications is "on" (the default) or "off".
	SettingNotifications = "notifications"
	// SettingMenuBar is "on" (the default) or "off": the icon in the menu bar.
	SettingMenuBar = "menu_bar"
	// SettingSystemLanguages remembers the system's preferred languages (comma
	// separated), so native parts that have no window (menu bar, notifications)
	// can speak the language the frontend resolved.
	SettingSystemLanguages = "system_languages"
)

// Shell is the operating system integration the settings view controls:
// start at login. Nil in Config = not available here (the card is hidden).
type Shell interface {
	// LaunchAtLogin says whether Zygos starts at login; ok is false when unknown.
	LaunchAtLogin() (on, ok bool)
	SetLaunchAtLogin(on bool) error
}

// NotificationsEnabled reads the notification setting (on unless switched off).
func (a *API) notificationsOn() bool {
	v, err := a.st.SettingString(ctx(), SettingNotifications, "on")
	return err != nil || v != "off"
}

// menuBarOn reads the menu bar icon setting (on unless switched off).
func (a *API) menuBarOn() bool {
	v, err := a.st.SettingString(ctx(), SettingMenuBar, "on")
	return err != nil || v != "off"
}

// SetMenuBarIcon shows or hides the icon of Zygos in the menu bar. The app keeps
// running either way; with the icon hidden the Dock icon is the way back to the window.
func (a *API) SetMenuBarIcon(on bool) (SettingsDTO, error) {
	v := "off"
	if on {
		v = "on"
	}
	if err := a.st.SetSettingString(ctx(), SettingMenuBar, v); err != nil {
		return SettingsDTO{}, fail(err)
	}
	a.host.Emit("menubar:changed", on)
	return a.Settings()
}

// SetNotifications switches system notifications about new measurements on or off.
func (a *API) SetNotifications(on bool) (SettingsDTO, error) {
	v := "off"
	if on {
		v = "on"
	}
	if err := a.st.SetSettingString(ctx(), SettingNotifications, v); err != nil {
		return SettingsDTO{}, fail(err)
	}
	return a.Settings()
}

// SetLaunchAtLogin registers or removes the login item.
func (a *API) SetLaunchAtLogin(on bool) (SettingsDTO, error) {
	if a.cfg.Shell == nil {
		return SettingsDTO{}, userError("unsupported", "starting at login is not supported on this system")
	}
	if err := a.cfg.Shell.SetLaunchAtLogin(on); err != nil {
		return SettingsDTO{}, userError("login_item", err.Error())
	}
	return a.Settings()
}

// rememberSystemLanguages stores the languages of the system (see SettingSystemLanguages).
func (a *API) rememberSystemLanguages(langs []string) {
	joined := strings.Join(langs, ",")
	if cur, _ := a.st.SettingString(ctx(), SettingSystemLanguages, ""); cur != joined {
		_ = a.st.SetSettingString(ctx(), SettingSystemLanguages, joined)
	}
}
