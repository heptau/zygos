package api

import (
	"errors"
	"fmt"
	"os"

	"github.com/heptau/zygos/internal/importer"
)

const maxImportFile = 16 << 20

// origin names where the text came from (importer.Origin*); empty = detected from the text
// (a file converted by the GUI, such as the OKOK spreadsheet, says so itself).
func (a *API) runImport(text, format, person, origin string, dry bool) (*importer.Result, error) {
	if origin == "" {
		origin = importer.OriginOf([]byte(text), format)
	}
	p, err := importer.Parse([]byte(text), format, person)
	if err != nil {
		return nil, userError("invalid", fail(err).Error())
	}
	res, err := importer.Import(ctx(), a.st, p, importer.Options{DryRun: dry, Location: a.loc, Origin: origin})
	if err != nil {
		return nil, fail(err)
	}
	if !dry && (res.PersonsCreated+res.HeightsCreated+res.MeasurementsCreated) > 0 {
		a.changed("people", "heights", "measurements")
	}
	return res, nil
}

// PreviewImport reports what an import would do and stores nothing.
// format is "auto", "json", "csv" or "okok"; person is the slug for CSV rows.
func (a *API) PreviewImport(text, format, person, origin string) (*importer.Result, error) {
	return a.runImport(text, format, person, origin, true)
}

// RunImport imports the text.
func (a *API) RunImport(text, format, person, origin string) (*importer.Result, error) {
	return a.runImport(text, format, person, origin, false)
}

// ImportSchema is the JSON Schema of the import format.
func (a *API) ImportSchema() string { return importer.Schema() }

// ImportFileDTO is a file chosen for import.
type ImportFileDTO struct {
	Name string `json:"name"`
	Text string `json:"text"`

	// Set when the file was the history export of the OKOK app: it is shown as
	// CSV in Text, and these say what the file said about itself.
	Source     string  `json:"source,omitempty"` // "okok"
	Origin     string  `json:"origin,omitempty"` // importer.Origin*, pass it back to Preview/RunImport
	PersonName string  `json:"person_name,omitempty"`
	Rows       int     `json:"rows,omitempty"`
	From       string  `json:"from,omitempty"`
	To         string  `json:"to,omitempty"`
	HeightCm   float64 `json:"height_cm,omitempty"`
}

// ReadImportFile lets the user choose a file and returns its text; an empty
// result means the dialog was dismissed.
func (a *API) ReadImportFile() (ImportFileDTO, error) {
	path, err := a.host.OpenFile("")
	if errors.Is(err, ErrCancelled) {
		return ImportFileDTO{}, nil
	}
	if err != nil {
		return ImportFileDTO{}, err
	}
	st, err := os.Stat(path)
	if err != nil {
		return ImportFileDTO{}, err
	}
	if st.Size() > maxImportFile {
		return ImportFileDTO{}, userError("invalid", fmt.Sprintf("the file is larger than %d MiB", maxImportFile>>20))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ImportFileDTO{}, err
	}
	if importer.IsXLSX(raw) { // the OKOK app exports its history as .xlsx: show it as CSV, which can be checked and edited
		text, info, err := importer.OKOKToCSV(raw, "")
		if err != nil {
			return ImportFileDTO{}, userError("invalid", fail(err).Error())
		}
		return ImportFileDTO{Name: st.Name(), Text: text, Source: "okok", Origin: importer.OriginOKOK, PersonName: info.Name, Rows: info.Rows, From: info.From, To: info.To, HeightCm: info.HeightCm}, nil
	}
	return ImportFileDTO{Name: st.Name(), Text: string(raw), Origin: importer.OriginOf(raw, "auto")}, nil
}
