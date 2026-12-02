package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/cli"
	"github.com/heptau/zygos/internal/platform"
)

//go:embed all:frontend
var assets embed.FS

func main() {
	// Subcommands run headless from the same (sandboxed) binary; no
	// arguments (or anything else, e.g. macOS' -psn_*) starts the GUI.
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "sniff":
			os.Exit(runSniff(os.Args[2:]))
		case "info":
			os.Exit(runInfo(os.Args[2:]))
		case "import":
			os.Exit(cli.Import(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
		case "persons":
			os.Exit(cli.Persons(os.Args[2:], os.Stdout, os.Stderr))
		case "mcp":
			os.Exit(cli.MCP(os.Args[2:], version, &mcp.StdioTransport{}, os.Stderr))
		}
	}
	runGUI()
}

func runGUI() {
	dataDir := ""
	for i, arg := range os.Args[1:] {
		if arg == "--data-dir" && i+2 < len(os.Args) {
			dataDir = os.Args[i+2]
		}
	}
	a, err := newApp(dataDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "zygos:", err)
		os.Exit(1)
	}
	err = wails.Run(&options.App{
		Title:            "Zygos",
		Width:            1180,
		Height:           780,
		MinWidth:         900,
		MinHeight:        600,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 255, G: 255, B: 255, A: 255},
		Menu:             appMenu(),
		OnStartup:        a.startup,
		OnShutdown:       a.shutdown,
		// Closing the window must not stop the scanner: a broadcast scale
		// has no memory, a measurement taken while we are not running is lost.
		HideWindowOnClose: true,
		Mac:               &mac.Options{},
		Bind:              []interface{}{a.api},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "zygos:", err)
		os.Exit(1)
	}
}

// appMenu gives macOS its standard menus; without them copy, paste and Cmd+Q do not work.
func appMenu() *menu.Menu {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return menu.NewMenuFromItems(menu.AppMenu(), menu.EditMenu(), menu.WindowMenu())
}

// runSniff prints raw advertisements: zygos sniff [--all] [--seconds N].
func runSniff(args []string) int {
	fs := flag.NewFlagSet("sniff", flag.ExitOnError)
	all := fs.Bool("all", false, "also print devices without manufacturer/service data")
	name := fs.String("name", "", "only devices whose name or address contains this text")
	minRSSI := fs.Int("min-rssi", 0, "only packets at least this strong, e.g. -70 (a scale next to you is stronger than -65)")
	repeat := fs.Bool("repeat", false, "also print identical packets again (by default a repeated payload is printed once)")
	seconds := fs.Int("seconds", 0, "stop after N seconds (0 = until interrupted)")
	_ = fs.Parse(args)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *seconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, durationSeconds(*seconds))
		defer cancel()
	}
	drivers := scaleDrivers()
	filter := &ble.SniffFilter{All: *all, Repeat: *repeat, Name: *name, MinRSSI: *minRSSI}
	ble.Run(ctx, ble.Handler{
		OnState: func(s ble.State, d string) { fmt.Fprintf(os.Stderr, "# state: %s %s\n", s, d) },
		OnAdv: func(a ble.Advertisement) {
			drv, model, recognised := drivers.Identify(a)
			if !filter.Show(a, recognised) {
				return
			}
			line := fmt.Sprintf("%s %s", a.At.Format("15:04:05.000"), a.Hex())
			if recognised {
				if r, err := drv.Decode(a); err == nil {
					line += fmt.Sprintf("  => %s [%s] %.2f kg final=%v extra=%v", drv.ID(), model, r.WeightKg, r.Final, r.Extra)
				}
			}
			fmt.Println(line)
		},
	})
	return 0
}

// runInfo prints where this process keeps its data, to compare the GUI and CLI view of the sandbox.
func runInfo(args []string) int {
	fs := flag.NewFlagSet("info", flag.ExitOnError)
	dataDir := fs.String("data-dir", "", "override data directory")
	_ = fs.Parse(args)
	dir, err := platform.DataDir(*dataDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "zygos:", err)
		return 1
	}
	home, _ := os.UserHomeDir()
	_ = json.NewEncoder(os.Stdout).Encode(map[string]string{
		"version": version, "dataDir": dir, "home": home, "sandboxed": strconv.FormatBool(platform.Sandboxed()),
	})
	return 0
}

func durationSeconds(n int) time.Duration { return time.Duration(n) * time.Second }
