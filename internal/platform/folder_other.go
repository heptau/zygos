//go:build !darwin

package platform

import "errors"

// PickFolder is not implemented natively here; see ErrPickUnsupported.
func PickFolder(title string) (path string, bookmark []byte, err error) {
	return "", nil, ErrPickUnsupported
}

// OpenFolder returns the plain path: outside the macOS sandbox a folder
// stays accessible and needs no persistent grant.
func OpenFolder(path string, bookmark []byte) (*Access, error) {
	if path == "" {
		return nil, errors.New("platform: no folder chosen")
	}
	return &Access{Dir: path}, nil
}
