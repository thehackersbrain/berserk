package cmd

import (
	"os"
	"path/filepath"

	"github.com/thehackersbrain/berserk/internal/registry"
)

// userConfigDisplay is the user's config file, as shown in messages.
const userConfigDisplay = "~/.config/berserk/config.yaml"

// loadConfig reads the config of a catalog dir. On top of the one that comes
// with the catalog go the keys the user has set, since git updates that file.
// A dir given with --config is used as it is.
func loadConfig(dir string) (registry.Config, error) {
	files := []string{filepath.Join(dir, "config.yaml")}
	if dir == defaultConfigDir {
		if home, err := os.UserConfigDir(); err == nil {
			files = append(files, filepath.Join(home, "berserk", "config.yaml"))
		}
	}
	return registry.LoadConfig(files...)
}
