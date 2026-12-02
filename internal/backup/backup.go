// Package backup keeps a few dated copies of the database in a folder the user
// chose. Losing a local database that has no cloud behind it is the worst
// thing that can happen, so once a folder is set Zygos makes one copy a day
// (VACUUM INTO, consistent while the app runs) and keeps the newest few. With
// no folder chosen nothing is written.
package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"github.com/heptau/zygos/internal/folderset"
	"github.com/heptau/zygos/internal/platform"
	"github.com/heptau/zygos/internal/store"
)

// Settings keys of the backup folder.
const (
	settingsKeyDir      = "backup_dir"
	settingsKeyBookmark = "backup_dir_bookmark"
)

// Folder is the remembered backup folder of a store.
func Folder(st *store.Store) folderset.Folder {
	return folderset.Folder{Store: st, DirKey: settingsKeyDir, BookmarkKey: settingsKeyBookmark}
}

// DefaultKeep is how many daily copies are kept.
const DefaultKeep = 7

// Config of a Backuper.
type Config struct {
	Store *store.Store
	// Open gives access to the backup folder (see Folder(st).Opener()); it
	// returns folderset.ErrNoFolder while none is chosen, and then nothing is done.
	Open func() (*platform.Access, error)
	// Keep is the number of copies to keep; 0 means DefaultKeep.
	Keep int
	// Every is how often Run checks whether today's copy exists; 0 means 30 minutes.
	Every time.Duration
	// Now is the clock; nil means time.Now (the local day decides the file name).
	Now func() time.Time
	// OnDone is called after every copy that was made or failed; may be nil.
	OnDone func(path string, err error)
}

// Backuper makes and rotates the copies.
type Backuper struct{ cfg Config }

// New creates a Backuper.
func New(cfg Config) *Backuper {
	if cfg.Keep <= 0 {
		cfg.Keep = DefaultKeep
	}
	if cfg.Every <= 0 {
		cfg.Every = 30 * time.Minute
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Backuper{cfg: cfg}
}

var namePattern = regexp.MustCompile(`^zygos-\d{4}-\d{2}-\d{2}\.db$`)

func fileName(t time.Time) string { return "zygos-" + t.Format("2006-01-02") + ".db" }

// Info describes one copy.
type Info struct {
	Name string
	Size int64
}

// open gives the folder, or nil access and no error while none is chosen.
func (b *Backuper) open() (*platform.Access, error) {
	if b.cfg.Open == nil {
		return nil, nil
	}
	access, err := b.cfg.Open()
	if errors.Is(err, folderset.ErrNoFolder) {
		return nil, nil
	}
	return access, err
}

// List returns the copies in the chosen folder, newest first (none without a folder).
func (b *Backuper) List() ([]Info, error) {
	access, err := b.open()
	if err != nil || access == nil {
		return nil, err
	}
	defer access.Release()
	return list(access.Dir)
}

func list(dir string) ([]Info, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, e := range entries {
		if e.IsDir() || !namePattern.MatchString(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Info{Name: e.Name(), Size: fi.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// Once makes today's copy unless no folder is chosen, it exists already or
// there is nothing to protect yet (no persons and no measurements), then
// removes the copies beyond Keep. It returns the path of a new copy, or "" if
// none was made.
func (b *Backuper) Once(ctx context.Context) (string, error) {
	access, err := b.open()
	if err != nil || access == nil {
		return "", err
	}
	defer access.Release()
	dir := access.Dir
	now := b.cfg.Now()
	path := filepath.Join(dir, fileName(now))
	made := ""
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		empty, err := b.empty(ctx)
		if err != nil {
			return "", err
		}
		if !empty {
			tmp := path + ".tmp" // never mistaken for a complete copy
			if err := b.cfg.Store.Backup(ctx, tmp); err != nil {
				_ = os.Remove(tmp)
				return "", err
			}
			if err := os.Rename(tmp, path); err != nil {
				_ = os.Remove(tmp)
				return "", fmt.Errorf("backup: %w", err)
			}
			made = path
		}
	} else if err != nil {
		return "", fmt.Errorf("backup: %w", err)
	}
	return made, rotate(dir, b.cfg.Keep)
}

func (b *Backuper) empty(ctx context.Context) (bool, error) {
	persons, err := b.cfg.Store.ListPersons(ctx)
	if err != nil {
		return false, err
	}
	if len(persons) > 0 {
		return false, nil
	}
	counts, err := b.cfg.Store.CountByStatus(ctx)
	if err != nil {
		return false, err
	}
	for _, n := range counts {
		if n > 0 {
			return false, nil
		}
	}
	return true, nil
}

// rotate removes the oldest copies beyond Keep (only files with our name pattern).
func rotate(dir string, keep int) error {
	files, err := list(dir)
	if err != nil {
		return err
	}
	var first error
	for i := keep; i < len(files); i++ {
		if err := os.Remove(filepath.Join(dir, files[i].Name)); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Run makes the daily copy in the background until ctx ends: at the start and
// then every Every (nothing happens while no folder is chosen).
func (b *Backuper) Run(ctx context.Context) {
	pass := func() {
		path, err := b.Once(ctx)
		if b.cfg.OnDone != nil && (path != "" || err != nil) {
			b.cfg.OnDone(path, err)
		}
	}
	pass()
	t := time.NewTicker(b.cfg.Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pass()
		}
	}
}
