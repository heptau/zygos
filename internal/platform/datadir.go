// Package platform holds OS-specific helpers: where Zygos keeps its data and
// how to tell whether it runs inside the macOS App Sandbox.
package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// DataDir returns (and creates) the directory holding the database. A
// non-empty override (the --data-dir flag) wins. On macOS inside the App
// Sandbox the OS redirects the home directory into
// ~/Library/Containers/<bundle id>/Data, so the same code lands in the container.
func DataDir(override string) (string, error) {
	dir := override
	if dir == "" {
		switch runtime.GOOS {
		case "linux":
			base := os.Getenv("XDG_DATA_HOME")
			if base == "" {
				home, err := os.UserHomeDir()
				if err != nil {
					return "", fmt.Errorf("home directory: %w", err)
				}
				base = filepath.Join(home, ".local", "share")
			}
			dir = filepath.Join(base, "zygos")
		default:
			base, err := os.UserConfigDir()
			if err != nil {
				return "", fmt.Errorf("config directory: %w", err)
			}
			dir = filepath.Join(base, "Zygos")
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create data directory: %w", err)
	}
	return dir, nil
}

// Sandboxed reports whether the process runs inside the macOS App Sandbox.
// APP_SANDBOX_CONTAINER_ID is not always set, so the redirected home
// directory (~/Library/Containers/<id>/Data) is checked as well.
func Sandboxed() bool {
	if os.Getenv("APP_SANDBOX_CONTAINER_ID") != "" {
		return true
	}
	home, err := os.UserHomeDir()
	return err == nil && strings.Contains(home, "/Library/Containers/")
}

// DBName is the file name of the database inside the data directory.
const DBName = "scale.db"

// DBPath is the database file in a data directory.
func DBPath(dataDir string) string { return filepath.Join(dataDir, DBName) }
