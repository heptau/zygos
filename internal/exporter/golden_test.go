package exporter

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/heptau/zygos/internal/metrics"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		check(t, os.MkdirAll("testdata", 0o755))
		check(t, os.WriteFile(path, got, 0o644))
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(want) != string(got) {
		t.Errorf("%s differs from the golden file (run with -update to accept):\n--- got ---\n%s", name, got)
	}
}

func TestGoldenFiles(t *testing.T) {
	st := openStore(t)
	f := build(t, st)
	e := New(Config{Store: st, Location: cest})
	golden(t, "jan.md", render(e.dataOf(t, f.jan), cest, metrics.FormulaVersion))
	golden(t, "kuba.md", render(e.dataOf(t, f.kuba), cest, metrics.FormulaVersion))
	golden(t, "AGENTS.md", agentsMD(metrics.FormulaVersion))
	persons, err := st.ListPersons(context.Background())
	check(t, err)
	stats, err := st.PersonStats(context.Background())
	check(t, err)
	golden(t, "INDEX.md", renderIndex(persons, stats, cest, metrics.FormulaVersion))
}

func TestRenderIsDeterministicAndOrderIndependent(t *testing.T) {
	st := openStore(t)
	f := build(t, st)
	e := New(Config{Store: st, Location: cest})
	d := e.dataOf(t, f.jan)
	first := render(d, cest, "1")
	if string(first) != string(render(d, cest, "1")) {
		t.Error("two renderings differ")
	}
	rev := d
	rev.Measurements = append(rev.Measurements[:0:0], d.Measurements...)
	for i, j := 0, len(rev.Measurements)-1; i < j; i, j = i+1, j-1 {
		rev.Measurements[i], rev.Measurements[j] = rev.Measurements[j], rev.Measurements[i]
	}
	rev.Heights = append(rev.Heights[:0:0], d.Heights...)
	for i, j := 0, len(rev.Heights)-1; i < j; i, j = i+1, j-1 {
		rev.Heights[i], rev.Heights[j] = rev.Heights[j], rev.Heights[i]
	}
	if string(first) != string(render(rev, cest, "1")) {
		t.Error("input order changes the output")
	}
}

func TestRenderContent(t *testing.T) {
	st := openStore(t)
	f := build(t, st)
	e := New(Config{Store: st, Location: cest})
	jan := string(render(e.dataOf(t, f.jan), cest, metrics.FormulaVersion))

	wants := []string{
		"generated_by: zygos\n", `person: "Jan Novák"`, "measurement_count: 5\n",
		"| 81.4 (raw 81.9) |", "| Bathroom |", "| Bedroom |", "| import |",
		"- Weight: 80.7 kg (raw 81.2 kg)",
		"current_height_source: estimated",
	}
	for _, want := range wants {
		if !strings.Contains(jan, want) {
			t.Errorf("jan.md lacks %q", want)
		}
	}
	// The queue and the ignored reading are not exported, and rows are newest first.
	if strings.Contains(jan, "95") || strings.Contains(jan, "61 ") {
		t.Error("an unassigned or ignored measurement leaked into the export")
	}
	if strings.Index(jan, "2026-05-01 07:30") > strings.Index(jan, "2026-03-01 08:30") {
		t.Error("history is not newest first")
	}
	// A height record within 3 days is measured (no tilde); others are marked as estimated.
	if !strings.Contains(jan, "| 2026-04-01 08:30 +02:00 | Bedroom | 81.4 (raw 81) | 515 | - | 180.4 |") {
		t.Errorf("measured height row missing:\n%s", jan)
	}
	if !strings.Contains(jan, "| ~180.4 |") {
		t.Error("estimated height must be marked with ~")
	}
	// A calibration that changes nothing shows no "raw".
	kuba := string(render(e.dataOf(t, f.kuba), cest, metrics.FormulaVersion))
	if !strings.Contains(kuba, "BMI percentile") || strings.Contains(kuba, "| - | - | - | - | - | - | - | - | auto |") {
		t.Error("child rows should carry the WHO percentile")
	}
}

func TestEmptyPerson(t *testing.T) {
	st := openStore(t)
	p := must(st.CreatePerson(ctx, storePerson("eva")))
	out := string(render(New(Config{Store: st, Location: cest}).dataOf(t, p), cest, "1"))
	for _, want := range []string{"measurement_count: 0", "No measurements yet.", "No height records."} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "current_height_cm") || strings.Contains(out, "last_measurement") {
		t.Error("fields without a value must be left out")
	}
}
