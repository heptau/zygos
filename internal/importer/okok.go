package importer

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The history export of the OKOK International app is an .xlsx file with one
// sheet: a title ("<name> - Measurement Data"), a line with gender, age and
// height of the profile, a summary line, then a header row
// (Date, Time, Weight(Kg), BMI, Fat(%), ...) and one row per weighing, newest
// first, dates as MM/DD/YYYY and times as HH:MM in the local time of the
// phone. Everything but date, time and weight is calculated by the app from
// the impedance, which the export does not contain, so it is not imported:
// Zygos computes its own values from the raw weight.

// OKOKInfo describes what was read from an OKOK export, for the user to check.
type OKOKInfo struct {
	Name     string  // from the title of the sheet; empty if absent
	Sex      string  // "M", "F" or ""
	Age      int     // years in the profile; 0 if absent
	HeightCm float64 // the height in the profile; 0 if absent
	Rows     int     // weighings read
	Skipped  int     // rows without a usable weight
	From, To string  // first and last day, YYYY-MM-DD
}

var errNotOKOK = errors.New("importer: not an OKOK history export")

// IsXLSX reports whether data starts like a zip archive (an .xlsx file).
func IsXLSX(data []byte) bool { return bytes.HasPrefix(data, []byte("PK\x03\x04")) }

// ParseOKOK reads the history export of the OKOK app. defaultPerson is the
// slug the weighings are assigned to (empty = they go to the queue).
func ParseOKOK(raw []byte, defaultPerson string) (*Payload, *OKOKInfo, error) {
	rows, err := sheetRows(raw)
	if err != nil {
		return nil, nil, err
	}
	info := &OKOKInfo{}
	hdr := -1
	for i, r := range rows {
		if len(r) >= 3 && strings.EqualFold(r[0], "Date") && strings.EqualFold(r[1], "Time") && strings.HasPrefix(strings.ToLower(r[2]), "weight") {
			hdr = i
			break
		}
	}
	if hdr < 0 {
		return nil, nil, errNotOKOK
	}
	readProfile(rows[:hdr], info)
	factor := 1.0
	switch unit := strings.ToLower(rows[hdr][2]); {
	case strings.Contains(unit, "(kg)"):
	case strings.Contains(unit, "(lb"):
		factor = 0.45359237
	default:
		return nil, nil, fmt.Errorf("importer: the weight column %q is not in kg or lb", rows[hdr][2])
	}

	p := &Payload{}
	var first, last time.Time
	for i := hdr + 1; i < len(rows); i++ {
		r := rows[i]
		if len(r) < 3 || r[0] == "" {
			continue
		}
		at, err := time.ParseInLocation("01/02/2006 15:04", r[0]+" "+r[1], time.UTC)
		if err != nil {
			return nil, nil, fmt.Errorf("importer: OKOK row %d: date and time %q %q are not MM/DD/YYYY and HH:MM", i+1, r[0], r[1])
		}
		w, err := strconv.ParseFloat(strings.ReplaceAll(r[2], ",", "."), 64)
		if err != nil || w <= 0 {
			info.Skipped++
			continue
		}
		w = roundTo(w*factor, 2)
		p.Measurements = append(p.Measurements, MeasurementIn{
			Person: defaultPerson, MeasuredAt: at.Format("2006-01-02T15:04"), WeightKg: &w,
		})
		if first.IsZero() || at.Before(first) {
			first = at
		}
		if at.After(last) {
			last = at
		}
	}
	if len(p.Measurements) == 0 {
		return nil, nil, errors.New("importer: the OKOK export has no weighings")
	}
	// Oldest first, like every other import.
	sort.SliceStable(p.Measurements, func(a, b int) bool { return p.Measurements[a].MeasuredAt < p.Measurements[b].MeasuredAt })
	info.Rows = len(p.Measurements)
	info.From, info.To = first.Format("2006-01-02"), last.Format("2006-01-02")
	if err := p.check(); err != nil {
		return nil, nil, err
	}
	return p, info, nil
}

// OKOKToCSV converts an OKOK export into CSV in the import format
// (measured_at, weight_kg[, person]), so it can be shown, checked and edited.
func OKOKToCSV(raw []byte, defaultPerson string) (string, *OKOKInfo, error) {
	p, info, err := ParseOKOK(raw, defaultPerson)
	if err != nil {
		return "", nil, err
	}
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	_ = w.Write([]string{"measured_at", "weight_kg"})
	for _, m := range p.Measurements {
		_ = w.Write([]string{m.MeasuredAt, strconv.FormatFloat(*m.WeightKg, 'f', -1, 64)})
	}
	w.Flush()
	return b.String(), info, w.Error()
}

func roundTo(v float64, dp int) float64 {
	f := 1.0
	for i := 0; i < dp; i++ {
		f *= 10
	}
	return float64(int64(v*f+0.5)) / f
}

var (
	reTitle  = regexp.MustCompile(`^(.*?)\s+-\s+Measurement Data$`)
	reGender = regexp.MustCompile(`(?i)Gender\s*[:：]\s*(\w+)`)
	reAge    = regexp.MustCompile(`(?i)Age\s*[:：]\s*(\d+)`)
	reHeight = regexp.MustCompile(`(?i)Height\s*[:：]\s*([\d.]+)\s*cm`)
)

func readProfile(rows [][]string, info *OKOKInfo) {
	for _, r := range rows {
		for _, c := range r {
			if m := reTitle.FindStringSubmatch(c); m != nil && info.Name == "" {
				info.Name = strings.TrimSpace(m[1])
			}
			if m := reGender.FindStringSubmatch(c); m != nil {
				switch strings.ToLower(m[1]) {
				case "male":
					info.Sex = "M"
				case "female":
					info.Sex = "F"
				}
			}
			if m := reAge.FindStringSubmatch(c); m != nil {
				info.Age, _ = strconv.Atoi(m[1])
			}
			if m := reHeight.FindStringSubmatch(c); m != nil {
				info.HeightCm, _ = strconv.ParseFloat(m[1], 64)
			}
		}
	}
}

// ---- a minimal .xlsx reader (zip + XML from the standard library) ----

const maxSheetBytes = 32 << 20

func readZipFile(zr *zip.Reader, name string) ([]byte, error) {
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		data, err := io.ReadAll(io.LimitReader(rc, maxSheetBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxSheetBytes {
			return nil, errors.New("importer: the spreadsheet is too large")
		}
		return data, nil
	}
	return nil, fmt.Errorf("importer: %s is missing in the spreadsheet", name)
}

type xlsxSST struct {
	SI []struct {
		T string `xml:"t"`
		R []struct {
			T string `xml:"t"`
		} `xml:"r"`
	} `xml:"si"`
}

type xlsxSheet struct {
	Rows []struct {
		Cells []struct {
			Ref string `xml:"r,attr"`
			Typ string `xml:"t,attr"`
			V   string `xml:"v"`
			IS  struct {
				T string `xml:"t"`
				R []struct {
					T string `xml:"t"`
				} `xml:"r"`
			} `xml:"is"`
		} `xml:"c"`
	} `xml:"sheetData>row"`
}

// sheetRows returns the cells of the first sheet as text, row by row, with
// empty cells kept so the columns line up.
func sheetRows(raw []byte) ([][]string, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, fmt.Errorf("importer: not a spreadsheet: %w", err)
	}
	var shared []string
	if data, err := readZipFile(zr, "xl/sharedStrings.xml"); err == nil {
		var sst xlsxSST
		if err := xml.Unmarshal(data, &sst); err != nil {
			return nil, fmt.Errorf("importer: spreadsheet strings: %w", err)
		}
		for _, si := range sst.SI {
			s := si.T
			for _, r := range si.R {
				s += r.T
			}
			shared = append(shared, s)
		}
	}
	sheetName := ""
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "xl/worksheets/sheet") && strings.HasSuffix(f.Name, ".xml") && (sheetName == "" || f.Name < sheetName) {
			sheetName = f.Name
		}
	}
	if sheetName == "" {
		return nil, errNotOKOK
	}
	data, err := readZipFile(zr, sheetName)
	if err != nil {
		return nil, err
	}
	var sh xlsxSheet
	if err := xml.Unmarshal(data, &sh); err != nil {
		return nil, fmt.Errorf("importer: spreadsheet sheet: %w", err)
	}
	out := make([][]string, 0, len(sh.Rows))
	for _, r := range sh.Rows {
		var row []string
		for _, c := range r.Cells {
			col := columnIndex(c.Ref)
			for len(row) <= col {
				row = append(row, "")
			}
			switch c.Typ {
			case "s":
				if i, err := strconv.Atoi(strings.TrimSpace(c.V)); err == nil && i >= 0 && i < len(shared) {
					row[col] = strings.TrimSpace(shared[i])
				}
			case "inlineStr":
				s := c.IS.T
				for _, x := range c.IS.R {
					s += x.T
				}
				row[col] = strings.TrimSpace(s)
			default:
				row[col] = strings.TrimSpace(c.V)
			}
		}
		out = append(out, row)
	}
	return out, nil
}

// columnIndex turns the column letters of a cell reference ("C12") into a 0-based index.
func columnIndex(ref string) int {
	n := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' {
			break
		}
		n = n*26 + int(r-'A') + 1
	}
	if n == 0 {
		return 0
	}
	return n - 1
}
