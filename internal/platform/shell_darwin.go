//go:build darwin

package platform

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework ServiceManagement -framework UserNotifications
#include <stdlib.h>
#include "shell_darwin.h"
*/
import "C"

import (
	"errors"
	"sync"
	"unsafe"
)

var (
	shellMu sync.Mutex
	shellT  Tray
)

//export zygosShellOpen
func zygosShellOpen() {
	shellMu.Lock()
	f := shellT.OnOpen
	shellMu.Unlock()
	if f != nil {
		go f()
	}
}

//export zygosShellQuit
func zygosShellQuit() {
	shellMu.Lock()
	f := shellT.OnQuit
	shellMu.Unlock()
	if f != nil {
		go f()
	}
}

// ShellSupported reports that the menu bar, notifications and login item exist here.
func ShellSupported() bool { return true }

// StartTray puts Zygos in the menu bar.
func StartTray(t Tray) {
	shellMu.Lock()
	shellT = t
	shellMu.Unlock()
	o, q := C.CString(t.OpenLabel), C.CString(t.QuitLabel)
	defer C.free(unsafe.Pointer(o))
	defer C.free(unsafe.Pointer(q))
	C.zygos_tray_start(o, q)
}

// SetTrayStatus sets the first (disabled) line of the menu; "" hides it.
func SetTrayStatus(text string) {
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	C.zygos_tray_set_status(c)
}

// StopTray removes the menu bar item.
func StopTray() { C.zygos_tray_stop() }

// Notify shows a system notification (asking for permission the first time).
func Notify(title, body string) {
	t, b := C.CString(title), C.CString(body)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(b))
	C.zygos_notify(t, b)
}

// LaunchAtLogin reports whether Zygos starts at login; ok is false when the system cannot say.
func LaunchAtLogin() (on, ok bool) {
	switch C.zygos_login_item_get() {
	case 1:
		return true, true
	case 0:
		return false, true
	}
	return false, false
}

// SetLaunchAtLogin registers or removes the login item.
func SetLaunchAtLogin(on bool) error {
	v := C.int(0)
	if on {
		v = 1
	}
	var cerr *C.char
	if C.zygos_login_item_set(v, &cerr) == 0 {
		defer C.free(unsafe.Pointer(cerr))
		return errors.New(C.GoString(cerr))
	}
	return nil
}
