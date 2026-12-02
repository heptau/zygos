package api

import "fmt"

// Settings keys of the look of the app.
const (
	SettingTheme     = "theme"      // "auto" (the default), "light" or "dark"
	SettingShowEmpty = "show_empty" // "on" or "off" (the default)
)

var themes = map[string]bool{"auto": true, "light": true, "dark": true}

func (a *API) theme() string {
	v, err := a.st.SettingString(ctx(), SettingTheme, "auto")
	if err != nil || !themes[v] {
		return "auto"
	}
	return v
}

// showEmpty: whether items that have no data (a chart without points, a value
// that cannot be computed) are shown. Off unless switched on.
func (a *API) showEmpty() bool {
	v, err := a.st.SettingString(ctx(), SettingShowEmpty, "off")
	return err == nil && v == "on"
}

// SetTheme stores the colour theme: "auto" (follow the system), "light" or "dark".
func (a *API) SetTheme(theme string) (SettingsDTO, error) {
	if !themes[theme] {
		return SettingsDTO{}, userError("invalid", fmt.Sprintf("unknown theme %q", theme))
	}
	if err := a.st.SetSettingString(ctx(), SettingTheme, theme); err != nil {
		return SettingsDTO{}, fail(err)
	}
	return a.Settings()
}

// SetShowEmpty chooses whether items without data are shown in the overview.
func (a *API) SetShowEmpty(show bool) (SettingsDTO, error) {
	v := "off"
	if show {
		v = "on"
	}
	if err := a.st.SetSettingString(ctx(), SettingShowEmpty, v); err != nil {
		return SettingsDTO{}, fail(err)
	}
	return a.Settings()
}
