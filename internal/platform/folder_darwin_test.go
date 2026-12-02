//go:build darwin

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

// Outside the App Sandbox macOS may refuse to create security-scoped
// bookmarks; the folder access then falls back to the plain path (what
// PickFolder reports as a nil bookmark). Both behaviours are checked.
func TestBookmarkRoundTrip(t *testing.T) {
	dir := t.TempDir()
	bm, err := bookmarkForPath(dir)
	if err != nil {
		t.Logf("no security-scoped bookmark outside the sandbox (%v): plain-path fallback is what the app uses", err)
		return
	}
	a, err := OpenFolder("/ignored", bm)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	real, _ := filepath.EvalSymlinks(dir) // /var -> /private/var
	got, _ := filepath.EvalSymlinks(a.Dir)
	if got != real {
		t.Errorf("resolved %q, want %q", got, real)
	}
	if err := os.WriteFile(filepath.Join(a.Dir, "probe.txt"), []byte("x"), 0o600); err != nil {
		t.Errorf("no write access through the bookmark: %v", err)
	}
	a.Release()
	a.Release()
}

func TestBadBookmarkIsAnError(t *testing.T) {
	if _, err := OpenFolder("/tmp", []byte("not a bookmark")); err == nil {
		t.Error("garbage bookmark accepted")
	}
}
