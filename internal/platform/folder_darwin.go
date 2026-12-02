//go:build darwin

package platform

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>
#include "folder_darwin.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"
)

// PickFolder shows the native folder panel. It returns the chosen path and,
// inside the App Sandbox, the security-scoped bookmark that restores access
// after a restart (nil when the process is not sandboxed: the path is enough).
// The bookmark is made from the panel's own NSURL, see folder_darwin.h.
func PickFolder(title string) (path string, bookmark []byte, err error) {
	ctitle := C.CString(title)
	defer C.free(unsafe.Pointer(ctitle))
	var (
		outPath      *C.char
		outBookmark  *C.uchar
		outLen       C.int
		outCancelled C.int
		outErr       *C.char
	)
	ok := C.zygos_pick_folder(ctitle, &outPath, &outBookmark, &outLen, &outCancelled, &outErr)
	if outCancelled != 0 {
		return "", nil, ErrCancelled
	}
	if ok == 0 {
		defer C.free(unsafe.Pointer(outErr))
		return "", nil, errors.New(C.GoString(outErr))
	}
	defer C.free(unsafe.Pointer(outPath))
	if outBookmark != nil {
		defer C.free(unsafe.Pointer(outBookmark))
		bookmark = C.GoBytes(unsafe.Pointer(outBookmark), outLen)
	}
	return C.GoString(outPath), bookmark, nil
}

// OpenFolder gives access to a folder chosen earlier. With bookmark data it
// resolves the bookmark and starts security-scoped access (the path argument
// is then only a fallback); without, the plain path is used, which is
// all an unsandboxed process needs.
func OpenFolder(path string, bookmark []byte) (*Access, error) {
	if len(bookmark) == 0 {
		if path == "" {
			return nil, errors.New("platform: no folder chosen")
		}
		return &Access{Dir: path}, nil
	}
	var (
		outPath      *C.char
		outHandle    unsafe.Pointer
		outRefreshed *C.uchar
		outRefLen    C.int
		outErr       *C.char
	)
	ok := C.zygos_resolve_bookmark((*C.uchar)(unsafe.Pointer(&bookmark[0])), C.int(len(bookmark)),
		&outPath, &outHandle, &outRefreshed, &outRefLen, &outErr)
	if ok == 0 {
		defer C.free(unsafe.Pointer(outErr))
		return nil, fmt.Errorf("platform: the chosen folder is no longer accessible (%s)", C.GoString(outErr))
	}
	defer C.free(unsafe.Pointer(outPath))
	a := &Access{Dir: C.GoString(outPath), release: func() { C.zygos_release(outHandle) }}
	if outRefreshed != nil {
		defer C.free(unsafe.Pointer(outRefreshed))
		a.Refreshed = C.GoBytes(unsafe.Pointer(outRefreshed), outRefLen)
	}
	return a, nil
}

// bookmarkForPath creates a security-scoped bookmark of a folder (tests).
func bookmarkForPath(path string) ([]byte, error) {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	var (
		out    *C.uchar
		outLen C.int
		outErr *C.char
	)
	if C.zygos_bookmark_path(cpath, &out, &outLen, &outErr) == 0 {
		defer C.free(unsafe.Pointer(outErr))
		return nil, errors.New(C.GoString(outErr))
	}
	defer C.free(unsafe.Pointer(out))
	return C.GoBytes(unsafe.Pointer(out), outLen), nil
}
