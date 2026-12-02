package exporter

import (
	"context"

	"github.com/heptau/zygos/internal/folderset"
	"github.com/heptau/zygos/internal/platform"
	"github.com/heptau/zygos/internal/store"
)

// Settings keys of the export folder.
const (
	settingsKeyDir      = "export_dir"
	settingsKeyBookmark = "export_dir_bookmark"
)

func folder(st *store.Store) folderset.Folder {
	return folderset.Folder{Store: st, DirKey: settingsKeyDir, BookmarkKey: settingsKeyBookmark}
}

// SetFolder remembers the export folder: its path and, inside the macOS
// sandbox, the security-scoped bookmark that keeps access across restarts
// (see platform.PickFolder).
func SetFolder(ctx context.Context, st *store.Store, path string, bookmark []byte) error {
	return folder(st).Set(ctx, path, bookmark)
}

// ClearFolder switches exporting off. Files already written stay where they are.
func ClearFolder(ctx context.Context, st *store.Store) error { return folder(st).Clear(ctx) }

// Folder returns the chosen export folder; set is false when there is none.
func Folder(ctx context.Context, st *store.Store) (path string, set bool, err error) {
	return folder(st).Get(ctx)
}

// FolderOpener returns the Open function of Config: it reads the folder from
// the settings on every call, so a change takes effect at once, and stores a
// renewed bookmark when macOS reports the old one stale.
func FolderOpener(st *store.Store) func() (*platform.Access, error) { return folder(st).Opener() }
