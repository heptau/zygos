package importer

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/heptau/zygos/internal/store"
)

// okokXLSX builds a spreadsheet shaped like the history export of the OKOK
// app (made-up values): shared strings for text, rows newest first.
func okokXLSX(t *testing.T, weightHeader string, rows [][]string) []byte {
	t.Helper()
	var strs []string
	idx := func(s string) int {
		for i, x := range strs {
			if x == s {
				return i
			}
		}
		strs = append(strs, s)
		return len(strs) - 1
	}
	cell := func(col, row int, s string) string {
		return fmt.Sprintf(`<c r="%c%d" t="s"><v>%d</v></c>`, 'A'+col, row, idx(s))
	}
	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	r := 1
	fmt.Fprintf(&sheet, `<row r="1">%s<c r="B1"/></row>`, cell(0, 1, "Testik - Measurement Data"))
	fmt.Fprintf(&sheet, `<row r="2">%s%s%s</row>`, cell(0, 2, "Gender：Male"), cell(6, 2, "Age：8Years"), cell(12, 2, "Height：119cm"))
	fmt.Fprintf(&sheet, `<row r="3">%s</row>`, cell(0, 3, "06/20/2024 - 12/01/2026   (895days)"))
	r = 4
	head := []string{"Date", "Time", weightHeader, "BMI", "Fat(%)"}
	sheet.WriteString(`<row r="4">`)
	for c, h := range head {
		sheet.WriteString(cell(c, 4, h))
	}
	sheet.WriteString(`</row>`)
	for _, row := range rows {
		r++
		fmt.Fprintf(&sheet, `<row r="%d">`, r)
		for c, v := range row {
			sheet.WriteString(cell(c, r, v))
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)
	var sst strings.Builder
	sst.WriteString(`<?xml version="1.0" encoding="UTF-8"?><sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	for _, s := range strs {
		fmt.Fprintf(&sst, `<si><t>%s</t></si>`, s)
	}
	sst.WriteString(`</sst>`)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{"xl/worksheets/sheet1.xml": sheet.String(), "xl/sharedStrings.xml": sst.String()} {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var okokRows = [][]string{
	{"12/01/2026", "06:46", "25.95", "18.3", "17.3"},
	{"11/27/2026", "06:44", "25.90", "18.3", "--"},
	{"07/27/2024", "10:18", "--", "15.9", "--"},
	{"06/20/2024", "18:54", "19.65", "15.9", "--"},
}

func TestParseOKOK(t *testing.T) {
	p, info, err := ParseOKOK(okokXLSX(t, "Weight(Kg)", okokRows), "vojta")
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "Testik" || info.Sex != "M" || info.Age != 8 || info.HeightCm != 119 || info.Rows != 3 || info.Skipped != 1 ||
		info.From != "2024-06-20" || info.To != "2026-12-01" {
		t.Errorf("info: %+v", info)
	}
	if len(p.Measurements) != 3 {
		t.Fatalf("measurements: %+v", p.Measurements)
	}
	first, last := p.Measurements[0], p.Measurements[2]
	if first.MeasuredAt != "2024-06-20T18:54" || *first.WeightKg != 19.65 || first.Person != "vojta" {
		t.Errorf("first (oldest first): %+v", first)
	}
	if last.MeasuredAt != "2026-12-01T06:46" || *last.WeightKg != 25.95 {
		t.Errorf("last: %+v", last)
	}
}

func TestOKOKPoundsAndErrors(t *testing.T) {
	p, _, err := ParseOKOK(okokXLSX(t, "Weight(Lb)", [][]string{{"01/02/2026", "07:00", "100"}}), "")
	if err != nil || *p.Measurements[0].WeightKg != 45.36 || p.Measurements[0].Person != "" {
		t.Errorf("pounds: %+v %v", p, err)
	}
	if _, _, err := ParseOKOK(okokXLSX(t, "Weight(st)", okokRows), ""); err == nil || !strings.Contains(err.Error(), "kg or lb") {
		t.Errorf("unit: %v", err)
	}
	if _, _, err := ParseOKOK(okokXLSX(t, "Weight(Kg)", [][]string{{"31/12/2026", "07:00", "80"}}), ""); err == nil || !strings.Contains(err.Error(), "MM/DD/YYYY") {
		t.Errorf("date: %v", err)
	}
	if _, _, err := ParseOKOK(okokXLSX(t, "Weight(Kg)", [][]string{{"01/02/2026", "07:00", "--"}}), ""); err == nil || !strings.Contains(err.Error(), "no weighings") {
		t.Errorf("no weights: %v", err)
	}
	if _, _, err := ParseOKOK([]byte("PK\x03\x04 broken"), ""); err == nil {
		t.Error("a broken archive must fail")
	}
	// a valid spreadsheet that is not an OKOK export
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("xl/worksheets/sheet1.xml")
	_, _ = w.Write([]byte(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>hello</t></is></c></row></sheetData></worksheet>`))
	_ = zw.Close()
	if _, _, err := ParseOKOK(buf.Bytes(), ""); err == nil || !strings.Contains(err.Error(), "not an OKOK") {
		t.Errorf("other spreadsheet: %v", err)
	}
}

func TestOKOKThroughParseAndImportIsIdempotent(t *testing.T) {
	raw := okokXLSX(t, "Weight(Kg)", okokRows)
	st := openStore(t)
	if _, err := st.CreatePerson(ctx, store.Person{Slug: "vojta", Name: "Vojta", Sex: "M", BirthDate: "2018-05-01"}); err != nil {
		t.Fatal(err)
	}
	p, err := Parse(raw, "auto", "vojta")
	if err != nil {
		t.Fatal(err)
	}
	res, err := Import(ctx, st, p, Options{})
	if err != nil || res.MeasurementsCreated != 3 || res.Errors != 0 {
		t.Fatalf("first import: %+v %v", res, err)
	}
	p, _ = Parse(raw, "okok", "vojta")
	if res, err = Import(ctx, st, p, Options{}); err != nil || res.MeasurementsCreated != 0 || res.MeasurementsDuplicate != 3 {
		t.Errorf("the same file again must add nothing: %+v %v", res, err)
	}
}

func TestOKOKToCSV(t *testing.T) {
	text, info, err := OKOKToCSV(okokXLSX(t, "Weight(Kg)", okokRows), "")
	if err != nil || info.Rows != 3 {
		t.Fatal(err, info)
	}
	want := "measured_at,weight_kg\n2024-06-20T18:54,19.65\n2026-11-27T06:44,25.9\n2026-12-01T06:46,25.95\n"
	if text != want {
		t.Errorf("csv:\n%s", text)
	}
	if _, err := ParseCSV(strings.NewReader(text), "x"); err != nil {
		t.Errorf("the csv must be readable by the CSV importer: %v", err)
	}
}
