package platform

// Tray is the menu bar item of the app (macOS). Labels are already translated.
type Tray struct {
	OpenLabel string
	QuitLabel string
	OnOpen    func() // the item "Open" or a click on a notification
	OnQuit    func()
}
