// Package folderset remembers a folder the user chose (the export folder, the
// backup folder) and opens it again later: its path and, inside the macOS
// sandbox, the security-scoped bookmark that keeps access across restarts (see
// platform.PickFolder). Every folder lives under two keys in the settings.
package folderset

import (
	"context"
	"errors"

	"github.com/heptau/zygos/internal/platform"
	"github.com/heptau/zygos/internal/store"
)

// ErrNoFolder is what Opener returns while no folder is chosen.
var ErrNoFolder = errors.New("folderset: no folder is set")

// Folder is one remembered folder.
type Folder struct {
	Store       *store.Store
	DirKey      string // settings key of the path
	BookmarkKey string // settings key of the bookmark
}

// Set remembers the folder: its path and, in the sandbox, its bookmark.
func (f Folder) Set(ctx context.Context, path string, bookmark []byte) error {
	if path == "" {
		return errors.New("folderset: empty folder")
	}
	return f.Store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.SetSettingString(ctx, f.DirKey, path); err != nil {
			return err
		}
		if len(bookmark) == 0 {
			return tx.DeleteSetting(ctx, f.BookmarkKey)
		}
		return tx.SetSetting(ctx, f.BookmarkKey, bookmark)
	})
}

// Clear forgets the folder. Files already written there stay.
func (f Folder) Clear(ctx context.Context) error {
	return f.Store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.DeleteSetting(ctx, f.DirKey); err != nil {
			return err
		}
		return tx.DeleteSetting(ctx, f.BookmarkKey)
	})
}

// Get returns the chosen folder; set is false when there is none.
func (f Folder) Get(ctx context.Context) (path string, set bool, err error) {
	path, err = f.Store.SettingString(ctx, f.DirKey, "")
	return path, path != "", err
}

// Opener returns a function that opens the folder (reading the settings on
// every call, so a change takes effect at once) and stores a renewed bookmark
// when macOS reports the old one stale. It returns ErrNoFolder if none is set.
func (f Folder) Opener() func() (*platform.Access, error) {
	return func() (*platform.Access, error) {
		ctx := context.Background()
		path, set, err := f.Get(ctx)
		if err != nil {
			return nil, err
		}
		if !set {
			return nil, ErrNoFolder
		}
		bookmark, err := f.Store.Setting(ctx, f.BookmarkKey)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		access, err := platform.OpenFolder(path, bookmark)
		if err != nil {
			return nil, err
		}
		if access.Refreshed != nil {
			_ = f.Store.SetSetting(ctx, f.BookmarkKey, access.Refreshed)
		}
		return access, nil
	}
}
