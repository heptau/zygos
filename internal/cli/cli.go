// Package cli implements the command-line subcommands of the Zygos binary
// that work on the database without the GUI. They run from the same
// (sandboxed) executable, so they see the same container as the GUI; input
// therefore comes from standard input, never from arbitrary file paths.
package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heptau/zygos/internal/directory"
	"github.com/heptau/zygos/internal/importer"
	"github.com/heptau/zygos/internal/mcpserver"
	"github.com/heptau/zygos/internal/platform"
	"github.com/heptau/zygos/internal/store"
)

// Exit codes.
const (
	ExitOK      = 0
	ExitFailure = 1 // bad usage, unreadable input, database error
	ExitPartial = 2 // finished, but some entries were rejected
)

// maxInput bounds what is read from standard input.
const maxInput = 16 << 20

func openStore(dataDir string) (*store.Store, error) {
	dir, err := platform.DataDir(dataDir)
	if err != nil {
		return nil, err
	}
	return store.Open(platform.DBPath(dir))
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// Import is `zygos import [--dry-run] [--format auto|json|csv|okok] [--person slug] [--schema] < data`.
func Import(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dry := fs.Bool("dry-run", false, "report what would happen, write nothing")
	format := fs.String("format", "auto", "input format: auto, json, csv or okok (.xlsx history of the OKOK app)")
	person := fs.String("person", "", "csv and okok: slug of the person the rows belong to (unless a row names one)")
	schema := fs.Bool("schema", false, "print the JSON Schema of the import format and exit")
	dataDir := fs.String("data-dir", "", "override the data directory")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: zygos import [--dry-run] [--format auto|json|csv|okok] [--person slug] [--schema] < data")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return ExitFailure
	}
	if *schema {
		fmt.Fprint(stdout, importer.Schema())
		return ExitOK
	}

	raw, err := io.ReadAll(io.LimitReader(stdin, maxInput+1))
	if err != nil {
		fmt.Fprintln(stderr, "zygos: reading input:", err)
		return ExitFailure
	}
	if len(raw) > maxInput {
		fmt.Fprintf(stderr, "zygos: input is larger than %d MiB\n", maxInput>>20)
		return ExitFailure
	}
	payload, err := importer.Parse(raw, *format, *person)
	if err != nil {
		fmt.Fprintln(stderr, "zygos:", err)
		return ExitFailure
	}

	st, err := openStore(*dataDir)
	if err != nil {
		fmt.Fprintln(stderr, "zygos:", err)
		return ExitFailure
	}
	defer st.Close()
	res, err := importer.Import(ctxBackground, st, payload, importer.Options{DryRun: *dry, Location: time.Local, Origin: importer.OriginOf(raw, *format)})
	if err != nil {
		fmt.Fprintln(stderr, "zygos:", err)
		return ExitFailure
	}
	if err := printJSON(stdout, res); err != nil {
		fmt.Fprintln(stderr, "zygos:", err)
		return ExitFailure
	}
	if res.Errors > 0 {
		return ExitPartial
	}
	return ExitOK
}

// Persons is `zygos persons`: who is stored, with what data, as JSON.
func Persons(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("persons", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", "", "override the data directory")
	if err := fs.Parse(args); err != nil {
		return ExitFailure
	}
	st, err := openStore(*dataDir)
	if err != nil {
		fmt.Fprintln(stderr, "zygos:", err)
		return ExitFailure
	}
	defer st.Close()

	rep, err := directory.Load(ctxBackground, st)
	if err != nil {
		fmt.Fprintln(stderr, "zygos:", err)
		return ExitFailure
	}
	if err := printJSON(stdout, rep); err != nil {
		fmt.Fprintln(stderr, "zygos:", err)
		return ExitFailure
	}
	return ExitOK
}

// MCP is `zygos mcp`: the Model Context Protocol server over the given transport
// (standard input and output in the real program). Nothing but protocol
// messages may be written to standard output while it runs.
func MCP(args []string, version string, transport mcp.Transport, stderr io.Writer) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", "", "override the data directory")
	if err := fs.Parse(args); err != nil {
		return ExitFailure
	}
	st, err := openStore(*dataDir)
	if err != nil {
		fmt.Fprintln(stderr, "zygos:", err)
		return ExitFailure
	}
	defer st.Close()
	ctx, stop := signal.NotifyContext(ctxBackground, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := mcpserver.Run(ctx, st, version, time.Local, transport); err != nil && ctx.Err() == nil && !errors.Is(err, io.EOF) {
		fmt.Fprintln(stderr, "zygos: mcp:", err)
		return ExitFailure
	}
	return ExitOK
}
