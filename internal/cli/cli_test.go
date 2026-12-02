package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heptau/zygos/internal/importer"
)

// run executes a subcommand against a data directory and returns exit code, stdout, stderr.
func runImport(t *testing.T, dir, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Import(append([]string{"--data-dir", dir}, args...), strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func runPersons(t *testing.T, dir string) (int, map[string]any) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Persons([]string{"--data-dir", dir}, &out, &errb)
	var v map[string]any
	if code == ExitOK {
		if err := json.Unmarshal(out.Bytes(), &v); err != nil {
			t.Fatalf("persons output is not JSON: %v\n%s", err, out.String())
		}
	}
	return code, v
}

const doc = `{"persons":[{"slug":"kuba","name":"Kuba","sex":"M","birth_date":"2015-04-02"}],
"heights":[{"person":"kuba","date":"2024-09-01","height_cm":132.5}],
"measurements":[
 {"person":"kuba","measured_at":"2024-09-01T07:30:00+02:00","weight_kg":28.4,"ref":"a"},
 {"person":"kuba","measured_at":"2024-09-08T07:30:00+02:00","weight_kg":28.6,"ref":"b"},
 {"measured_at":"2024-09-09T07:30:00+02:00","weight_kg":70.1}]}`

func decode(t *testing.T, s string) importer.Result {
	t.Helper()
	var r importer.Result
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		t.Fatalf("stdout is not a result: %v\n%s", err, s)
	}
	return r
}

func TestImportAndPersons(t *testing.T) {
	dir := t.TempDir()
	if code, v := runPersons(t, dir); code != ExitOK || len(v["persons"].([]any)) != 0 || v["unassigned_measurements"].(float64) != 0 {
		t.Fatalf("empty database: %d %v", code, v)
	}

	code, out, errs := runImport(t, dir, doc)
	if code != ExitOK || errs != "" {
		t.Fatalf("import: code %d, stderr %q", code, errs)
	}
	if r := decode(t, out); r.PersonsCreated != 1 || r.HeightsCreated != 1 || r.MeasurementsCreated != 3 || r.MeasurementsUnassigned != 1 || r.DryRun {
		t.Errorf("result: %+v", r)
	}

	_, v := runPersons(t, dir)
	k := v["persons"].([]any)[0].(map[string]any)
	if k["slug"] != "kuba" || k["measurements"].(float64) != 2 || k["heights"].(float64) != 1 || k["tolerance_kg"].(float64) != 2.5 ||
		k["first_measurement"] != "2024-09-01T05:30:00Z" || k["last_measurement"] != "2024-09-08T05:30:00Z" {
		t.Errorf("person: %v", k)
	}
	if v["unassigned_measurements"].(float64) != 1 {
		t.Errorf("queue: %v", v)
	}

	// Importing the same file again adds nothing and still exits 0.
	code, out, _ = runImport(t, dir, doc)
	if r := decode(t, out); code != ExitOK || r.MeasurementsCreated != 0 || r.MeasurementsDuplicate != 3 || r.PersonsExisting != 1 {
		t.Errorf("second import: %d %+v", code, r)
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	dir := t.TempDir()
	code, out, _ := runImport(t, dir, doc, "--dry-run")
	if r := decode(t, out); code != ExitOK || !r.DryRun || r.MeasurementsCreated != 3 {
		t.Errorf("dry run: %d %+v", code, r)
	}
	if _, v := runPersons(t, dir); len(v["persons"].([]any)) != 0 || v["unassigned_measurements"].(float64) != 0 {
		t.Errorf("dry run wrote: %v", v)
	}
}

func TestRejectedEntriesGiveExitCode2(t *testing.T) {
	dir := t.TempDir()
	bad := `{"measurements":[{"measured_at":"2026-05-01T07:30:00Z","weight_kg":80},{"measured_at":"2026-05-02T07:30:00Z","weight_kg":-1}]}`
	code, out, _ := runImport(t, dir, bad)
	r := decode(t, out)
	if code != ExitPartial || r.MeasurementsCreated != 1 || r.Errors != 1 || len(r.Items) != 1 || r.Items[0].Index != 1 {
		t.Errorf("%d %+v", code, r)
	}
}

func TestFailures(t *testing.T) {
	dir := t.TempDir()
	cases := map[string][]string{
		"invalid JSON":   {`{"measurements": [`},
		"empty input":    {``},
		"unknown format": {doc, "--format", "xml"},
		"csv as json":    {"measured_at,weight_kg\n2026-05-01T07:30:00Z,80\n", "--format", "json"},
		"bad flag":       {doc, "--nope"},
	}
	for name, c := range cases {
		code, out, errs := runImport(t, dir, c[0], c[1:]...)
		if code != ExitFailure || out != "" || errs == "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q", name, code, out, errs)
		}
	}
	huge := strings.Repeat(" ", maxInput+1)
	if code, _, errs := runImport(t, dir, huge); code != ExitFailure || !strings.Contains(errs, "larger than") {
		t.Errorf("huge input: %d %q", code, errs)
	}
	var out, errb bytes.Buffer
	if code := Persons([]string{"--bogus"}, &out, &errb); code != ExitFailure {
		t.Errorf("persons bad flag: %d", code)
	}
}

func TestCSVInput(t *testing.T) {
	dir := t.TempDir()
	if code, _, errs := runImport(t, dir, doc); code != ExitOK {
		t.Fatal(errs)
	}
	csv := "measured_at;weight_kg;impedance_ohm\n2024-09-15T07:30:00+02:00;28,9;640\n"
	// Format is detected (it does not start with '{'); the person comes from the flag.
	code, out, errs := runImport(t, dir, csv, "--person", "kuba")
	if r := decode(t, out); code != ExitOK || r.MeasurementsCreated != 1 || r.MeasurementsUnassigned != 0 {
		t.Fatalf("csv: %d %+v %s", code, r, errs)
	}
	if _, v := runPersons(t, dir); v["persons"].([]any)[0].(map[string]any)["measurements"].(float64) != 3 {
		t.Errorf("after csv: %v", v)
	}
	// Without --person the rows go to the queue.
	csv = "measured_at,weight_kg\n2024-09-16T07:30:00+02:00,70\n"
	if _, out, _ := runImport(t, dir, csv, "--format", "csv"); decode(t, out).MeasurementsUnassigned != 1 {
		t.Errorf("csv without person: %s", out)
	}
}

func TestSchemaNeedsNoDatabase(t *testing.T) {
	var out, errb bytes.Buffer
	// An unusable data directory proves that --schema never opens the database.
	code := Import([]string{"--schema", "--data-dir", "/dev/null/nope"}, strings.NewReader(""), &out, &errb)
	if code != ExitOK || out.String() != importer.Schema() {
		t.Fatalf("code %d, stderr %q", code, errb.String())
	}
	var v map[string]any
	if err := json.Unmarshal(out.Bytes(), &v); err != nil || v["title"] != "Zygos import" {
		t.Errorf("schema output: %v %v", err, v)
	}
}

// zygos mcp serves the database of --data-dir; data imported by the CLI show up through MCP.
func TestMCPCommand(t *testing.T) {
	dir := t.TempDir()
	if code, _, errs := runImport(t, dir, doc); code != ExitOK {
		t.Fatal(errs)
	}
	serverT, clientT := mcp.NewInMemoryTransports()
	done := make(chan int, 1)
	var stderr bytes.Buffer
	go func() { done <- MCP([]string{"--data-dir", dir}, "test", serverT, &stderr) }()

	client := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cs, err := client.Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_persons"})
	if err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if !strings.Contains(string(raw), `"slug":"kuba"`) || !strings.Contains(string(raw), `"unassigned_measurements":1`) {
		t.Errorf("list_persons: %s", raw)
	}
	_ = cs.Close()
	select {
	case code := <-done:
		if code != ExitOK {
			t.Errorf("exit code %d, stderr %q", code, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not stop after the client left")
	}
	// Bad usage.
	if code := MCP([]string{"--nope"}, "t", serverT, &stderr); code != ExitFailure {
		t.Errorf("bad flag: %d", code)
	}
}
