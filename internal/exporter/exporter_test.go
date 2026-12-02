package exporter

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/heptau/zygos/internal/platform"
	"github.com/heptau/zygos/internal/store"
)

func opener(dir *string) func() (*platform.Access, error) {
	return func() (*platform.Access, error) {
		if *dir == "" {
			return nil, ErrDisabled
		}
		return &platform.Access{Dir: *dir}, nil
	}
}

func names(v []string) []string {
	out := append([]string(nil), v...)
	sort.Strings(out)
	return out
}

// withoutIndex drops INDEX.md: it is rewritten only when its own content changes, which TestIndex checks.
func withoutIndex(v []string) []string {
	var out []string
	for _, n := range v {
		if n != indexFile {
			out = append(out, n)
		}
	}
	return out
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func ls(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	check(t, err)
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func setup(t *testing.T) (*Exporter, *store.Store, fixture, string) {
	t.Helper()
	st := openStore(t)
	f := build(t, st)
	dir := t.TempDir()
	e := New(Config{Store: st, Location: cest, Open: opener(&dir)})
	return e, st, f, dir
}

func TestFirstSyncWritesEverythingThenNothing(t *testing.T) {
	e, _, _, dir := setup(t)
	rep := must(e.Sync(ctx))
	if !reflect.DeepEqual(names(rep.Written), []string{"AGENTS.md", "INDEX.md", "jan.md", "kuba.md"}) || len(rep.Errors) != 0 {
		t.Fatalf("first sync: %+v", rep)
	}
	if !reflect.DeepEqual(ls(t, dir), []string{"AGENTS.md", "INDEX.md", "jan.md", "kuba.md"}) { // no .tmp leftovers
		t.Errorf("files: %v", ls(t, dir))
	}
	if rep := must(e.Sync(ctx)); len(rep.Written)+len(rep.Removed)+len(rep.Errors) != 0 {
		t.Errorf("an unchanged database must write nothing: %+v", rep)
	}
	if rep := must(e.ExportAll(ctx)); len(rep.Written) != 4 {
		t.Errorf("ExportAll: %+v", rep)
	}
}

func TestOnlyChangedPersonsAreRewritten(t *testing.T) {
	e, st, f, dir := setup(t)
	must(e.Sync(ctx))

	sync := func(name string, want ...string) {
		t.Helper()
		rep := must(e.Sync(ctx))
		if !reflect.DeepEqual(names(withoutIndex(rep.Written)), want) {
			t.Errorf("%s: wrote %v, want %v", name, rep.Written, want)
		}
	}
	weighAt := func(p *store.Person, day int) store.Measurement {
		return weigh(t, st, p, &f.bath, utc(2026, 5, day, 5, 0), 80, ip(500), nil, store.StatusAuto)
	}

	m := weighAt(&f.jan, 3)
	sync("new measurement of jan", "jan.md")
	if !strings.Contains(read(t, dir, "jan.md"), "measurement_count: 6") {
		t.Error("jan.md was not updated")
	}

	check(t, st.SetAssignment(ctx, m.ID, &f.kuba.ID, store.StatusManual)) // a correction touches both people
	sync("reassignment", "jan.md", "kuba.md")

	check(t, st.UpsertHeight(ctx, f.kuba.ID, "2026-05-01", 143))
	sync("height of kuba", "kuba.md")

	f.jan.Name = "Honza Novák"
	check(t, st.UpdatePerson(ctx, f.jan))
	sync("profile of jan", "jan.md")
	if !strings.Contains(read(t, dir, "jan.md"), "# Honza Novák") {
		t.Error("new name missing")
	}

	check(t, st.UpdateDeviceCalibration(ctx, f.bed.ID, 0.6, 1)) // kuba weighs on the bedroom scale, jan does too once
	sync("calibration of the bedroom scale", "jan.md", "kuba.md")
	check(t, st.UpdateDeviceCalibration(ctx, f.bath.ID, -0.7, 1))
	sync("calibration of the bathroom scale", "jan.md", "kuba.md") // kuba's reassigned reading came from it

	check(t, st.DeleteMeasurement(ctx, m.ID))
	sync("deleted measurement", "kuba.md")

	rep := must(e.Sync(ctx))
	if len(rep.Written) != 0 {
		t.Errorf("settled: %+v", rep)
	}
}

func TestSlugChangeAndPersonDeletionRemoveFiles(t *testing.T) {
	e, st, f, dir := setup(t)
	must(e.Sync(ctx))

	f.jan.Slug = "honza"
	check(t, st.UpdatePerson(ctx, f.jan))
	rep := must(e.Sync(ctx))
	if !reflect.DeepEqual(withoutIndex(rep.Written), []string{"honza.md"}) || !reflect.DeepEqual(rep.Removed, []string{"jan.md"}) {
		t.Errorf("rename: %+v", rep)
	}
	check(t, st.DeletePerson(ctx, f.kuba.ID))
	rep = must(e.Sync(ctx))
	if !reflect.DeepEqual(rep.Removed, []string{"kuba.md"}) || len(withoutIndex(rep.Written)) != 0 {
		t.Errorf("delete: %+v", rep)
	}
	if !reflect.DeepEqual(ls(t, dir), []string{"AGENTS.md", "INDEX.md", "honza.md"}) {
		t.Errorf("files: %v", ls(t, dir))
	}
	// The measurements of the deleted person went back to the queue, so nothing of them is exported.
	if strings.Contains(read(t, dir, "honza.md"), "Kuba") {
		t.Error("deleted person leaked")
	}
}

func TestMissingFileIsRegenerated(t *testing.T) {
	e, _, _, dir := setup(t)
	must(e.Sync(ctx))
	check(t, os.Remove(filepath.Join(dir, "jan.md")))
	check(t, os.Remove(filepath.Join(dir, "AGENTS.md")))
	check(t, os.Remove(filepath.Join(dir, "INDEX.md")))
	rep := must(e.Sync(ctx))
	if !reflect.DeepEqual(names(rep.Written), []string{"AGENTS.md", "INDEX.md", "jan.md"}) {
		t.Errorf("%+v", rep)
	}
}

func TestChangedFolderEquationsOrLayoutRewriteEverything(t *testing.T) {
	e, st, _, dir := setup(t)
	must(e.Sync(ctx))

	other := t.TempDir()
	dirPtr := &other
	e2 := New(Config{Store: st, Location: cest, Open: opener(dirPtr)})
	if rep := must(e2.Sync(ctx)); len(rep.Written) != 4 {
		t.Errorf("new folder: %+v", rep)
	}
	if !reflect.DeepEqual(ls(t, dir), []string{"AGENTS.md", "INDEX.md", "jan.md", "kuba.md"}) {
		t.Error("the old folder must be left alone")
	}

	e3 := New(Config{Store: st, Location: cest, Open: opener(dirPtr), formulaVersion: "9999.1"})
	if rep := must(e3.Sync(ctx)); len(rep.Written) != 4 {
		t.Errorf("new formula version: %+v", rep)
	}
	if !strings.Contains(read(t, other, "jan.md"), `formula_version: "9999.1"`) || !strings.Contains(read(t, other, "AGENTS.md"), "formula_version: 9999.1") {
		t.Error("files do not carry the new version")
	}
	if rep := must(e3.Sync(ctx)); len(rep.Written) != 0 {
		t.Errorf("settled: %+v", rep)
	}
}

func TestDisabledWritesNothing(t *testing.T) {
	st := openStore(t)
	build(t, st)
	empty := ""
	for _, e := range []*Exporter{New(Config{Store: st}), New(Config{Store: st, Open: opener(&empty)})} {
		rep, err := e.Sync(ctx)
		if err != nil || !rep.Disabled || len(rep.Written) != 0 {
			t.Errorf("%+v %v", rep, err)
		}
	}
}

func TestForeignFilesAreNeverTouched(t *testing.T) {
	e, st, f, dir := setup(t)
	mine := filepath.Join(dir, "jan.md")
	check(t, os.WriteFile(mine, []byte("my own notes about Jan\n"), 0o644))
	rep := must(e.Sync(ctx))
	if !reflect.DeepEqual(names(rep.Written), []string{"AGENTS.md", "INDEX.md", "kuba.md"}) || len(rep.Errors) != 1 || !strings.Contains(rep.Errors[0], "jan.md") {
		t.Fatalf("%+v", rep)
	}
	if read(t, dir, "jan.md") != "my own notes about Jan\n" {
		t.Error("a foreign file was overwritten")
	}
	// The failed person is retried, and a file written by Zygos that the user later replaced is not deleted.
	rep = must(e.Sync(ctx))
	if len(rep.Errors) != 1 {
		t.Errorf("retry: %+v", rep)
	}
	check(t, os.WriteFile(filepath.Join(dir, "kuba.md"), []byte("replaced by the user\n"), 0o644))
	check(t, st.DeletePerson(ctx, f.kuba.ID))
	rep = must(e.Sync(ctx))
	if len(rep.Removed) != 0 || len(rep.Errors) < 1 || read(t, dir, "kuba.md") != "replaced by the user\n" {
		t.Errorf("removal of a replaced file: %+v", rep)
	}
}

func TestWriteIsAtomic(t *testing.T) {
	dir := t.TempDir()
	check(t, writeFile(dir, "a.md", []byte(marker+"\nold\n")))
	check(t, writeFile(dir, "a.md", []byte(marker+"\nnew\n")))
	if got := read(t, dir, "a.md"); got != marker+"\nnew\n" {
		t.Errorf("content: %q", got)
	}
	if !reflect.DeepEqual(ls(t, dir), []string{"a.md"}) {
		t.Errorf("temporary file left: %v", ls(t, dir))
	}
	// A rename that cannot succeed (the target is a directory) leaves no temporary file behind.
	check(t, os.Mkdir(filepath.Join(dir, "b.md"), 0o755))
	if err := writeFile(dir, "b.md", []byte("x")); err == nil {
		t.Error("expected an error")
	}
	if !reflect.DeepEqual(ls(t, dir), []string{"a.md", "b.md"}) {
		t.Errorf("after failure: %v", ls(t, dir))
	}
	for _, bad := range []string{"../escape.md", "sub/x.md", "/abs.md"} {
		if err := writeFile(dir, bad, []byte("x")); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestOneBrokenFileDoesNotStopTheOthers(t *testing.T) {
	e, _, _, dir := setup(t)
	check(t, os.Mkdir(filepath.Join(dir, "jan.md"), 0o755)) // cannot be replaced by a file
	rep := must(e.Sync(ctx))
	if !reflect.DeepEqual(names(rep.Written), []string{"AGENTS.md", "INDEX.md", "kuba.md"}) || len(rep.Errors) != 1 {
		t.Errorf("%+v", rep)
	}
}

func TestFolderSettings(t *testing.T) {
	st := openStore(t)
	if _, set, _ := Folder(ctx, st); set {
		t.Fatal("no folder yet")
	}
	open := FolderOpener(st)
	if _, err := open(); err != ErrDisabled {
		t.Errorf("without a folder: %v", err)
	}
	dir := t.TempDir()
	check(t, SetFolder(ctx, st, dir, nil))
	if p, set, _ := Folder(ctx, st); !set || p != dir {
		t.Errorf("Folder = %q %v", p, set)
	}
	a, err := open()
	if err != nil || a.Dir != dir {
		t.Fatalf("%+v %v", a, err)
	}
	a.Release()
	if err := SetFolder(ctx, st, "", nil); err == nil {
		t.Error("empty folder accepted")
	}
	check(t, ClearFolder(ctx, st))
	if _, err := open(); err != ErrDisabled {
		t.Errorf("after clearing: %v", err)
	}
}

// Run picks up changes made through another connection (another process) and in this one (Notify).
func TestRunFollowsChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scale.db")
	st := must(store.Open(path))
	defer st.Close()
	other := must(store.Open(path)) // stands in for the CLI/MCP process
	defer other.Close()
	f := build(t, st)
	dir := t.TempDir()

	var syncs atomic.Int32
	e := New(Config{Store: st, Location: cest, Open: opener(&dir), PollInterval: 10 * time.Millisecond, Debounce: 20 * time.Millisecond,
		OnSync: func(Report, error) { syncs.Add(1) }})
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { e.Run(runCtx); close(done) }()
	defer func() { cancel(); <-done }()

	waitFor := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitFor("the first export", func() bool { return fileExists(filepath.Join(dir, "jan.md")) })

	// A burst of external changes ends in one up-to-date file, with few passes.
	before := syncs.Load()
	for day := 3; day < 8; day++ {
		m := store.Measurement{MeasuredAt: utc(2026, 5, day, 5, 0), Source: store.SourceBLE, WeightKg: 80, DeviceID: &f.bath.ID,
			PersonID: &f.jan.ID, Status: store.StatusAuto}
		must(other.InsertMeasurement(ctx, m))
	}
	waitFor("the external changes", func() bool { return strings.Contains(read(t, dir, "jan.md"), "measurement_count: 10") })
	if n := syncs.Load() - before; n > 4 {
		t.Errorf("a burst of 5 writes caused %d passes", n)
	}

	check(t, st.UpsertHeight(ctx, f.kuba.ID, "2026-05-02", 143))
	e.Notify()
	waitFor("the notified change", func() bool { return strings.Contains(read(t, dir, "kuba.md"), "2026-05-02 | 143.0") })
}

func TestIndexListsEveryoneAndFollowsTheData(t *testing.T) {
	e, st, f, dir := setup(t)
	must(e.Sync(ctx))
	idx := read(t, dir, "INDEX.md")
	for _, want := range []string{"generated_by: zygos", "persons: 2", "[jan.md](jan.md)", "[kuba.md](kuba.md)", "2026-05-01T09:00:00+02:00"} {
		if !strings.Contains(idx, want) {
			t.Errorf("INDEX.md lacks %q:\n%s", want, idx)
		}
	}
	// A height record changes nothing the index shows, so it is not rewritten ...
	check(t, st.UpsertHeight(ctx, f.kuba.ID, "2026-05-01", 143))
	if rep := must(e.Sync(ctx)); contains(rep.Written, indexFile) {
		t.Errorf("index rewritten without a change: %+v", rep)
	}
	// ... a new measurement does.
	weigh(t, st, &f.jan, &f.bath, utc(2026, 5, 3, 5, 0), 80, ip(500), nil, store.StatusAuto)
	if rep := must(e.Sync(ctx)); !contains(rep.Written, indexFile) {
		t.Errorf("index not rewritten: %+v", rep)
	}
	if !strings.Contains(read(t, dir, "INDEX.md"), "2026-05-03T07:00:00+02:00") {
		t.Errorf("last measurement of jan missing:\n%s", read(t, dir, "INDEX.md"))
	}
}

func contains(v []string, s string) bool {
	for _, x := range v {
		if x == s {
			return true
		}
	}
	return false
}
