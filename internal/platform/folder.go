package platform

import "errors"

var (
	// ErrCancelled is returned by PickFolder when the user closes the panel.
	ErrCancelled = errors.New("platform: folder selection cancelled")
	// ErrPickUnsupported is returned by PickFolder on platforms without a
	// native implementation here; the GUI then uses the Wails folder dialog,
	// which needs no persistent grant on those platforms.
	ErrPickUnsupported = errors.New("platform: native folder picker is not available")
)

// Access is access to a user-chosen folder. Release must be called once the
// caller is done with it (it ends the security-scoped access on macOS).
type Access struct {
	// Dir is the folder's path, valid until Release.
	Dir string
	// Refreshed is new bookmark data when the stored one was stale and had to
	// be renewed; persist it in place of the old one. Nil otherwise.
	Refreshed []byte
	release   func()
}

// Release ends the access. It is safe to call more than once.
func (a *Access) Release() {
	if a.release != nil {
		a.release()
		a.release = nil
	}
}
