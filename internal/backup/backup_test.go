package backup

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/heptau/zygos/internal/folderset"
	"github.com/heptau/zygos/internal/platform"
	"github.com/heptau/zygos/internal/store"
)

var ctx = context.Background()

func open(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "scale.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// into is the Open function of a folder that exists.
func into(dir string) func() (*platform.Access, error) {
	return func() (*platform.Access, error) { return &platform.Access{Dir: dir}, nil }
}

func person(t *testing.T, st *store.Store) {
	t.Helper()
	if _, err := st.CreatePerson(ctx, store.Person{Slug: "jan", Name: "Jan", Sex: "M", BirthDate: "1985-03-02"}); err != nil {
		t.Fatal(err)
	}
}

func names(t *testing.T, b *Backuper) []string {
	t.Helper()
	list, err := b.List()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, i := range list {
		out = append(out, i.Name)
	}
	return out
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }
func (c *clock) day(d int)      { c.t = time.Date(2026, 6, d, 10, 0, 0, 0, time.Local) }

func TestNothingToProtectNothingWritten(t *testing.T) {
	st := open(t)
	b := New(Config{Store: st, Open: into(filepath.Join(t.TempDir(), "backups"))})
	if path, err := b.Once(ctx); path != "" || err != nil {
		t.Fatalf("empty database: %q %v", path, err)
	}
	if got := names(t, b); len(got) != 0 {
		t.Errorf("files %v", got)
	}
}

func TestOneCopyADayAndRotation(t *testing.T) {
	st := open(t)
	person(t, st)
	dir := t.TempDir()
	c := &clock{}
	b := New(Config{Store: st, Open: into(dir), Keep: 3, Now: c.now})

	c.day(1)
	path, err := b.Once(ctx)
	if err != nil || filepath.Base(path) != "zygos-2026-06-01.db" {
		t.Fatalf("first: %q %v", path, err)
	}
	if again, err := b.Once(ctx); again != "" || err != nil { // same day: nothing new
		t.Errorf("same day: %q %v", again, err)
	}
	for d := 2; d <= 5; d++ {
		c.day(d)
		if p, err := b.Once(ctx); p == "" || err != nil {
			t.Fatalf("day %d: %q %v", d, p, err)
		}
	}
	want := []string{"zygos-2026-06-05.db", "zygos-2026-06-04.db", "zygos-2026-06-03.db"}
	if got := names(t, b); !reflect.DeepEqual(got, want) {
		t.Errorf("kept %v, want %v", got, want)
	}
}

func TestRotationLeavesForeignFilesAlone(t *testing.T) {
	st := open(t)
	person(t, st)
	dir := t.TempDir()
	for _, n := range []string{"notes.txt", "zygos-old.db", "zygos-2026-05-01.db.tmp"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := &clock{}
	b := New(Config{Store: st, Open: into(dir), Keep: 1, Now: c.now})
	for d := 1; d <= 3; d++ {
		c.day(d)
		if _, err := b.Once(ctx); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(dir)
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	want := []string{"notes.txt", "zygos-2026-05-01.db.tmp", "zygos-2026-06-03.db", "zygos-old.db"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("directory %v, want %v", got, want)
	}
}

func TestCopyIsAUsableDatabase(t *testing.T) {
	st := open(t)
	person(t, st)
	dir := t.TempDir()
	b := New(Config{Store: st, Open: into(dir)})
	path, err := b.Once(ctx)
	if err != nil || path == "" {
		t.Fatalf("%q %v", path, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("no temporary file must remain: %v", entries)
	}
	copyDB, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	if ps, err := copyDB.ListPersons(ctx); err != nil || len(ps) != 1 || ps[0].Slug != "jan" {
		t.Errorf("persons in the copy: %v %v", ps, err)
	}
}

func TestWithoutAFolderNothingHappens(t *testing.T) {
	st := open(t)
	person(t, st)
	none := func() (*platform.Access, error) { return nil, folderset.ErrNoFolder }
	b := New(Config{Store: st, Open: none})
	if path, err := b.Once(ctx); path != "" || err != nil {
		t.Errorf("no folder: %q %v", path, err)
	}
	if list, err := b.List(); len(list) != 0 || err != nil {
		t.Errorf("list: %v %v", list, err)
	}
	if b2 := New(Config{Store: st}); b2 != nil {
		if path, err := b2.Once(ctx); path != "" || err != nil {
			t.Errorf("no opener: %q %v", path, err)
		}
	}
}

func TestChosenFolderThroughTheSettings(t *testing.T) {
	st := open(t)
	person(t, st)
	b := New(Config{Store: st, Open: Folder(st).Opener()})
	if path, err := b.Once(ctx); path != "" || err != nil {
		t.Fatalf("before choosing: %q %v", path, err)
	}
	dir := t.TempDir()
	if err := Folder(st).Set(ctx, dir, nil); err != nil {
		t.Fatal(err)
	}
	path, err := b.Once(ctx)
	if err != nil || filepath.Dir(path) != dir {
		t.Fatalf("after choosing: %q %v", path, err)
	}
	if got := names(t, b); len(got) != 1 {
		t.Errorf("copies: %v", got)
	}
	if err := Folder(st).Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if got := names(t, b); len(got) != 0 {
		t.Errorf("without a folder there is nothing to list: %v", got)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error("clearing the folder must leave the copies where they are")
	}
}

func TestRunMakesACopyAtTheStartAndStops(t *testing.T) {
	st := open(t)
	person(t, st)
	done := make(chan string, 1)
	b := New(Config{Store: st, Open: into(t.TempDir()), Every: time.Hour, OnDone: func(p string, err error) { done <- p }})
	c, cancel := context.WithCancel(ctx)
	finished := make(chan struct{})
	go func() { b.Run(c); close(finished) }()
	select {
	case p := <-done:
		if p == "" {
			t.Error("no path reported")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no copy at the start")
	}
	cancel()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}
