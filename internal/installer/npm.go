package installer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/thehackersbrain/berserk/internal/registry"
)

// npm 12 skips the install scripts of packages nobody approved and still exits
// 0, which leaves tools without the parts they compile. Whoever wrote the
// catalog entry has already vetted the package.
const npmRunScripts = "--dangerously-allow-all-scripts"

// NpmSystemPrefix is where berserk up to 0.5.0 installed npm tools, with sudo.
// pacman's own npm packages live there too. A variable so tests can replace it.
var NpmSystemPrefix = "/usr"

// npmPrefix is where npm tools go: ~/.local, so they need no root and stay out
// of pacman's way.
func npmPrefix() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("npm tools go in ~/.local: %w", err)
	}
	return filepath.Join(home, ".local"), nil
}

// npmSpec is what to install: a package, with a version or tag if the catalog
// asks for one.
func npmSpec(tool registry.Tool) string {
	if tool.Package != "" {
		return tool.Package
	}
	return tool.Name
}

// npmName is the package without the version: @openai/codex@latest is
// @openai/codex. That's its folder, and all `npm uninstall` accepts.
func npmName(tool registry.Tool) string {
	spec := npmSpec(tool)
	if i := strings.LastIndex(spec, "@"); i > 0 {
		return spec[:i]
	}
	return spec
}

func npmHas(prefix, name string) bool {
	_, err := os.Lstat(npmDir(prefix, name))
	return err == nil
}

func npmDir(prefix, name string) string {
	return filepath.Join(prefix, "lib/node_modules", name)
}

// Npm installs a tool, or updates it to what its catalog entry asks for. If
// berserk installed it before, a copy left in /usr by an old version is removed
// afterwards: /usr/bin comes first in PATH, so it would hide the new one.
func Npm(tool registry.Tool, installedBefore bool) error {
	prefix, err := npmPrefix()
	if err != nil {
		return err
	}
	if err := runCmd("npm", "install", "-g", "--prefix", prefix, npmRunScripts, npmSpec(tool)); err != nil {
		return err
	}
	name := npmName(tool)
	if !installedBefore || !npmHas(NpmSystemPrefix, name) {
		return nil
	}
	owner, err := PacmanOwner(npmDir(NpmSystemPrefix, name))
	if err == nil && owner != "" {
		return nil // pacman's copy, not ours
	}
	if err == nil {
		err = npmUninstallSystem(name)
	}
	if err != nil {
		return fmt.Errorf("installed in %s, but the old copy in %s is still there: %w", prefix, NpmSystemPrefix, err)
	}
	fmt.Fprintf(os.Stderr, "  %s moved from %s to %s\n", tool.Name, NpmSystemPrefix, prefix)
	return nil
}

// NpmRemove removes a tool from ~/.local, and from /usr if it's still there.
func NpmRemove(tool registry.Tool) error {
	prefix, err := npmPrefix()
	if err != nil {
		return err
	}
	name := npmName(tool)
	// `npm uninstall` exits 0 for packages it doesn't have, so look first.
	found := npmHas(prefix, name)
	if found {
		if err := runCmd("npm", "uninstall", "-g", "--prefix", prefix, name); err != nil {
			return err
		}
	}
	if npmHas(NpmSystemPrefix, name) {
		owner, err := PacmanOwner(npmDir(NpmSystemPrefix, name))
		switch {
		case err != nil:
			return err
		case owner == "":
			return npmUninstallSystem(name)
		case !found:
			return fmt.Errorf("it belongs to the pacman package %s; remove it with: sudo pacman -Rns %s", owner, owner)
		}
	}
	if !found {
		return errors.New("it isn't installed with npm")
	}
	return nil
}

func npmUninstallSystem(name string) error {
	return runCmd("sudo", "npm", "uninstall", "-g", "--prefix", NpmSystemPrefix, name)
}
