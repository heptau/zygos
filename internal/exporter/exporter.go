package exporter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/heptau/zygos/internal/folderset"
	"github.com/heptau/zygos/internal/metrics"
	"github.com/heptau/zygos/internal/platform"
	"github.com/heptau/zygos/internal/store"
)

// ErrDisabled is what a folder opener returns while no export folder is set.
var ErrDisabled = folderset.ErrNoFolder

// Config of an Exporter.
type Config struct {
	Store *store.Store
	// Open gives access to the export folder (see FolderOpener). Nil, or
	// returning ErrDisabled, switches exporting off.
	Open func() (*platform.Access, error)
	// Location is the time zone of the timestamps in the files; nil = local.
	Location *time.Location
	// OnSync is called after every background synchronisation.
	OnSync func(Report, error)

	// PollInterval and Debounce tune Run; zero means 2 s and 1 s.
	PollInterval time.Duration
	Debounce     time.Duration

	formulaVersion string // tests only
}

// Report says what a synchronisation did.
type Report struct {
	Disabled bool
	Written  []string // file names written
	Removed  []string // file names removed
	Errors   []string // problems with single files; the others were still handled
}

// Exporter keeps the export folder in line with the database.
type Exporter struct {
	cfg    Config
	mu     sync.Mutex // one synchronisation at a time
	notify chan struct{}
}

// New creates an Exporter.
func New(cfg Config) *Exporter {
	if cfg.Location == nil {
		cfg.Location = time.Local
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = 2 * time.Second
	}
	if cfg.Debounce == 0 {
		cfg.Debounce = time.Second
	}
	if cfg.formulaVersion == "" {
		cfg.formulaVersion = metrics.FormulaVersion
	}
	return &Exporter{cfg: cfg, notify: make(chan struct{}, 1)}
}

// Notify tells Run that data changed in this process.
func (e *Exporter) Notify() {
	select {
	case e.notify <- struct{}{}:
	default:
	}
}

// settingsKeyState holds what was exported last.
const settingsKeyState = "export_state"

type fileState struct {
	Rev  int64  `json:"rev"`
	Slug string `json:"slug"`
}

type state struct {
	Dir            string               `json:"dir"`
	FormulaVersion string               `json:"formula_version"`
	FormatVersion  int                  `json:"format_version"`
	Persons        map[string]fileState `json:"persons"` // person id -> what was written
}

func (e *Exporter) loadState(ctx context.Context) state {
	var s state
	if raw, err := e.cfg.Store.Setting(ctx, settingsKeyState); err == nil {
		_ = json.Unmarshal(raw, &s) // unreadable state = export everything
	}
	if s.Persons == nil {
		s.Persons = map[string]fileState{}
	}
	return s
}

// Sync rewrites the files of the persons whose data changed since the last
// export (and everything after a change of folder, equations or layout).
func (e *Exporter) Sync(ctx context.Context) (Report, error) { return e.sync(ctx, false) }

// ExportAll rewrites every file.
func (e *Exporter) ExportAll(ctx context.Context) (Report, error) { return e.sync(ctx, true) }

func (e *Exporter) sync(ctx context.Context, force bool) (Report, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var rep Report
	if e.cfg.Open == nil {
		rep.Disabled = true
		return rep, nil
	}
	access, err := e.cfg.Open()
	if errors.Is(err, ErrDisabled) {
		rep.Disabled = true
		return rep, nil
	}
	if err != nil {
		return rep, err
	}
	defer access.Release()
	dir := access.Dir

	st := e.loadState(ctx)
	full := force || st.Dir != dir || st.FormulaVersion != e.cfg.formulaVersion || st.FormatVersion != formatVersion
	if full && !force {
		st.Persons = map[string]fileState{} // keep nothing: every person is rewritten
	}

	persons, err := e.cfg.Store.ListPersons(ctx)
	if err != nil {
		return rep, err
	}
	next := map[string]fileState{}
	seen := map[string]bool{}
	for _, p := range persons {
		id := strconv.FormatInt(p.ID, 10)
		seen[id] = true
		prev, known := st.Persons[id]
		name := p.Slug + ".md"
		if !full && known && prev.Rev == p.DataRev && prev.Slug == p.Slug && fileExists(filepath.Join(dir, name)) {
			next[id] = prev
			continue
		}
		// p.DataRev was read before the data below: a change in between only makes the next sync redo this person.
		data, err := e.load(ctx, p)
		if err == nil {
			err = writeFile(dir, name, render(data, e.cfg.Location, e.cfg.formulaVersion))
		}
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: %v", name, err))
			if known { // keep the old state, so it is retried
				next[id] = prev
			}
			continue
		}
		rep.Written = append(rep.Written, name)
		next[id] = fileState{Rev: p.DataRev, Slug: p.Slug}
		if known && prev.Slug != p.Slug { // renamed: the file of the old slug is obsolete
			e.remove(dir, prev.Slug+".md", &rep)
		}
	}
	for id, old := range st.Persons { // deleted persons
		if !seen[id] {
			e.remove(dir, old.Slug+".md", &rep)
		}
	}

	stats, err := e.cfg.Store.PersonStats(ctx)
	if err != nil {
		return rep, err
	}
	index := renderIndex(persons, stats, e.cfg.Location, e.cfg.formulaVersion)
	if current, err := os.ReadFile(filepath.Join(dir, indexFile)); full || err != nil || !bytes.Equal(current, index) {
		if err := writeFile(dir, indexFile, index); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: %v", indexFile, err))
		} else {
			rep.Written = append(rep.Written, indexFile)
		}
	}

	agents := agentsMD(e.cfg.formulaVersion)
	if current, err := os.ReadFile(filepath.Join(dir, agentsFile)); full || err != nil || !bytes.Equal(current, agents) {
		if err := writeFile(dir, agentsFile, agents); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: %v", agentsFile, err))
		} else {
			rep.Written = append(rep.Written, agentsFile)
		}
	}

	raw, err := json.Marshal(state{Dir: dir, FormulaVersion: e.cfg.formulaVersion, FormatVersion: formatVersion, Persons: next})
	if err == nil {
		err = e.cfg.Store.SetSetting(ctx, settingsKeyState, raw)
	}
	return rep, err
}

// load collects the data of one person.
func (e *Exporter) load(ctx context.Context, p store.Person) (personData, error) {
	st := e.cfg.Store
	d := personData{Person: p, Devices: map[int64]store.Device{}}
	var err error
	if d.Heights, err = st.ListHeights(ctx, p.ID); err != nil {
		return d, err
	}
	d.Measurements, err = st.ListMeasurements(ctx, store.MeasurementFilter{
		PersonID: &p.ID, Statuses: []string{store.StatusAuto, store.StatusManual}, Asc: true})
	if err != nil {
		return d, err
	}
	for _, m := range d.Measurements {
		if m.DeviceID == nil {
			continue
		}
		if _, ok := d.Devices[*m.DeviceID]; !ok {
			dev, err := st.GetDevice(ctx, *m.DeviceID)
			if err != nil {
				return d, err
			}
			d.Devices[dev.ID] = dev
		}
	}
	return d, nil
}

// remove deletes a file that Zygos wrote earlier, never one it did not.
func (e *Exporter) remove(dir, name string, rep *Report) {
	path := filepath.Join(dir, name)
	ours, exists, err := ownedByZygos(path)
	switch {
	case err != nil:
		rep.Errors = append(rep.Errors, fmt.Sprintf("%s: %v", name, err))
	case !exists:
	case !ours:
		rep.Errors = append(rep.Errors, fmt.Sprintf("%s: not removed, it is not a Zygos export any more", name))
	default:
		if err := os.Remove(path); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: %v", name, err))
		} else {
			rep.Removed = append(rep.Removed, name)
		}
	}
}

// ownedByZygos reports whether the file exists and starts with Zygos' marker.
func ownedByZygos(path string) (ours, exists bool, err error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := f.Read(head)
	return bytes.Contains(head[:n], []byte(marker)), true, nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// writeFile replaces dir/name atomically (a temporary file, then a rename),
// unless the target exists and is not a file of Zygos.
func writeFile(dir, name string, data []byte) error {
	if filepath.Base(name) != name {
		return fmt.Errorf("unsafe file name %q", name)
	}
	path := filepath.Join(dir, name)
	if ours, exists, err := ownedByZygos(path); err != nil {
		return err
	} else if exists && !ours {
		return errors.New("a file with this name exists and was not written by Zygos; it is left alone")
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if serr := f.Sync(); werr == nil {
		werr = serr
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmp)
		return werr
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Run synchronises in the background until ctx ends: once at the start, then
// whenever Notify was called or another process changed the database
// (checked every PollInterval), grouping changes within Debounce into one pass.
func (e *Exporter) Run(ctx context.Context) {
	pass := func() {
		rep, err := e.Sync(ctx)
		if e.cfg.OnSync != nil {
			e.cfg.OnSync(rep, err)
		}
	}
	// The baseline is read before the first pass: a change made while it runs
	// then still differs from it and triggers another pass.
	version, _ := e.cfg.Store.DataVersion(ctx)
	pass()
	tick := time.NewTicker(e.cfg.PollInterval)
	defer tick.Stop()
	for {
		trigger := false
		select {
		case <-ctx.Done():
			return
		case <-e.notify:
			trigger = true
		case <-tick.C:
			if v, err := e.cfg.Store.DataVersion(ctx); err == nil && v != version {
				version, trigger = v, true
			}
		}
		if !trigger {
			continue
		}
		select { // let a burst of changes settle
		case <-ctx.Done():
			return
		case <-time.After(e.cfg.Debounce):
		}
		select {
		case <-e.notify:
		default:
		}
		if v, err := e.cfg.Store.DataVersion(ctx); err == nil {
			version = v
		}
		pass()
	}
}
