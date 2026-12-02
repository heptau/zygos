//go:build !darwin

package platform

import "errors"

// ShellSupported is false here: no menu bar item, system notifications or login item yet.
func ShellSupported() bool { return false }

func StartTray(Tray)            {}
func SetTrayStatus(string)      {}
func StopTray()                 {}
func Notify(title, body string) {}

func LaunchAtLogin() (on, ok bool) { return false, false }

func SetLaunchAtLogin(bool) error {
	return errors.New("platform: launch at login is not supported here")
}
