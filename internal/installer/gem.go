package installer

import (
	"path/filepath"

	"github.com/thehackersbrain/berserk/internal/registry"
)

func gemName(tool registry.Tool) string {
	if tool.Package != "" {
		return tool.Package
	}
	return tool.Name
}

func Gem(tool registry.Tool) error {
	return runCmd("gem", "install", "--user-install", gemName(tool))
}

// GemUpgrade updates a gem. `gem update` exits 0 without doing anything when the
// gem isn't there, so then it's installed again.
func GemUpgrade(tool registry.Tool) error {
	if has, err := userHasGem(gemName(tool)); err != nil {
		return err
	} else if !has {
		return Gem(tool)
	}
	return runCmd("gem", "update", "--user-install", gemName(tool))
}

// userHasGem looks only at the user's gems: Ruby from pacman brings its own.
func userHasGem(name string) (bool, error) {
	home, err := output("gem", "env", "user_gemhome")
	if err != nil {
		return false, err
	}
	specs, err := filepath.Glob(filepath.Join(home, "specifications", name+"-[0-9]*.gemspec"))
	return len(specs) > 0, err
}
