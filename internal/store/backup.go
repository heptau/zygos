package store

import (
	"context"
	"fmt"
	"io"
	"os"
)

// Backup writes a consistent copy of the whole database to path (a single
// file, made with VACUUM INTO). An existing file at path is overwritten in
// place.
//
// The copy is made in a temporary file first and then written into path as
// plain bytes. Inside the macOS App Sandbox a save panel grants access to the
// chosen file only: SQLite must not be the one to delete, create or journal
// files next to it, so it never sees the destination at all. The temporary
// file lives next to the database (the app's own folder, always writable): the
// system temporary directory is not necessarily available inside the sandbox.
func (s *Store) Backup(ctx context.Context, path string) error {
	tmp, err := os.CreateTemp(s.dir, ".backup-*.tmp") // s.dir empty (not opened by Open): the system default
	if err != nil {
		return fmt.Errorf("store: backup: %w", err)
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(tmpPath) // VACUUM INTO wants a file that does not exist
	defer os.Remove(tmpPath)

	if _, err := s.q.ExecContext(ctx, `VACUUM INTO ?`, tmpPath); err != nil {
		return fmt.Errorf("store: backup: %w", err)
	}
	src, err := os.Open(tmpPath)
	if err != nil {
		return fmt.Errorf("store: backup: %w", err)
	}
	defer src.Close()
	dst, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("store: backup: %w", err)
	}
	_, cerr := io.Copy(dst, src)
	if serr := dst.Sync(); cerr == nil {
		cerr = serr
	}
	if xerr := dst.Close(); cerr == nil {
		cerr = xerr
	}
	if cerr != nil {
		return fmt.Errorf("store: backup: %w", cerr)
	}
	return nil
}
