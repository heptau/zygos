package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenFolderPlainPath(t *testing.T) {
	dir := t.TempDir()
	a, err := OpenFolder(dir, nil)
	if err != nil || a.Dir != dir || a.Refreshed != nil {
		t.Fatalf("%+v %v", a, err)
	}
	a.Release()
	a.Release() // harmless twice
	if _, err := OpenFolder("", nil); err == nil {
		t.Error("an empty path without a bookmark must be an error")
	}
}

func TestDataDirAndSandboxDetection(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a b", "data")
	got, err := DataDir(dir)
	if err != nil || got != dir {
		t.Fatalf("%q %v", got, err)
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		t.Errorf("not created: %v", err)
	}
	if DBPath(dir) != filepath.Join(dir, "scale.db") {
		t.Errorf("DBPath = %q", DBPath(dir))
	}
}
