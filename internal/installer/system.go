package installer

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/thehackersbrain/berserk/internal/registry"
)

// systemPkg is the pacman package for a `system` tool: arch_package, or the
// tool's own name when that's unset.
func systemPkg(tool registry.Tool) string {
	if tool.ArchPackage != "" {
		return tool.ArchPackage
	}
	return tool.Name
}

func System(tool registry.Tool, assumeYes bool) error {
	return runPacman(assumeYes, []string{"-S", "--needed"}, systemPkg(tool))
}

// SystemUpdate makes `berserk update <system-tool>` actually pull a newer
// version. It's a full `pacman -Syu`: refreshing the db for one package alone
// would be a partial upgrade, which Arch doesn't support.
func SystemUpdate(tool registry.Tool, assumeYes bool) error {
	return runPacman(assumeYes, []string{"-Syu"}, systemPkg(tool))
}

// SystemUpgrade updates every pacman package.
func SystemUpgrade(assumeYes bool) error {
	return runPacman(assumeYes, []string{"-Syu"})
}

// PacmanHas reports whether a package is installed, whoever installed it.
func PacmanHas(pkg string) (bool, error) {
	c := exec.Command("pacman", "-Qq", "--", pkg)
	c.Env = append(os.Environ(), "LC_ALL=C")
	out, err := c.CombinedOutput()
	if err == nil {
		return true, nil
	}
	if strings.Contains(string(out), "was not found") {
		return false, nil
	}
	return false, fmt.Errorf("asking pacman about %s: %w: %s", pkg, err, strings.TrimSpace(string(out)))
}

// InRepos reports whether pacman can install name: a package, a group, or
// something a package provides.
func InRepos(name string) (bool, error) {
	// -dd: only the name matters here, not its dependencies.
	c := exec.Command("pacman", "-Spdd", "--print-format", "%n", "--", name)
	c.Env = append(os.Environ(), "LC_ALL=C")
	out, err := c.CombinedOutput()
	if err == nil {
		return true, nil
	}
	if strings.Contains(string(out), "target not found") {
		return false, nil
	}
	return false, fmt.Errorf("looking up %s with pacman: %w: %s", name, err, strings.TrimSpace(string(out)))
}

// PacmanOwner returns the package that owns path, or "" when none does. Any
// other pacman failure is an error, so a packaged binary is never overwritten
// just because the check broke.
func PacmanOwner(path string) (string, error) {
	c := exec.Command("pacman", "-Qqo", "--", path)
	c.Env = append(os.Environ(), "LC_ALL=C")
	var stderr strings.Builder
	c.Stderr = &stderr
	out, err := c.Output()
	switch {
	case err == nil:
		pkg := strings.TrimSpace(string(out))
		if pkg == "" {
			return "", fmt.Errorf("checking which package owns %s: pacman printed nothing", path)
		}
		return pkg, nil
	case errors.Is(err, exec.ErrNotFound), strings.Contains(stderr.String(), "No package owns"):
		return "", nil
	default:
		return "", fmt.Errorf("checking which package owns %s: %w: %s", path, err, strings.TrimSpace(stderr.String()))
	}
}

func runPacman(assumeYes bool, op []string, pkgs ...string) error {
	args := append([]string{"pacman"}, op...)
	if assumeYes {
		args = append(args, "--noconfirm")
	}
	return runPkgMgrCmd(assumeYes, append(args, pkgs...)...)
}
