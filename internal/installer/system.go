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

// SystemAll installs the packages of several `system` tools with one pacman
// call: that's one question, and one search for dependencies. pacman installs
// nothing if it doesn't know one of the names, so those are left out and
// returned.
func SystemAll(tools []registry.Tool, assumeYes bool) (unknown []string, err error) {
	var pkgs []string
	for _, t := range tools {
		pkgs = append(pkgs, systemPkg(t))
	}
	if ok, err := InRepos(pkgs...); err != nil {
		return nil, err
	} else if !ok {
		var known []string
		for i, p := range pkgs {
			ok, err := InRepos(p)
			if err != nil {
				return nil, err
			}
			if ok {
				known = append(known, p)
			} else {
				unknown = append(unknown, tools[i].Name)
			}
		}
		pkgs = known
	}
	if len(pkgs) == 0 {
		return unknown, nil
	}
	return unknown, runPacman(assumeYes, []string{"-S", "--needed"}, pkgs...)
}

// Describe fills in the descriptions that `system` tools leave to pacman. What
// it doesn't know stays empty.
func Describe(tools []registry.Tool) {
	byPkg := map[string][]int{}
	args := []string{"-Si", "--"}
	for i, t := range tools {
		if t.Installer != "system" || t.Description != "" {
			continue
		}
		pkg := systemPkg(t)
		if byPkg[pkg] == nil {
			args = append(args, pkg)
		}
		byPkg[pkg] = append(byPkg[pkg], i)
	}
	if len(byPkg) == 0 {
		return
	}
	c := exec.Command("pacman", args...)
	c.Env = append(os.Environ(), "LC_ALL=C")
	out, _ := c.Output() // fails if one is unknown, but prints the others
	pkg := ""
	for _, l := range strings.Split(string(out), "\n") {
		key, value, _ := strings.Cut(l, " : ")
		switch strings.TrimSpace(key) {
		case "Name":
			pkg = strings.TrimSpace(value)
		case "Description":
			for _, i := range byPkg[pkg] {
				tools[i].Description = strings.TrimSpace(value)
			}
			delete(byPkg, pkg) // the first repo that has it counts
		}
	}
}

// SystemUpgrade updates every pacman package. It's also how a single `system`
// tool is updated: refreshing the db for one package alone would be a partial
// upgrade, which Arch doesn't support.
func SystemUpgrade(assumeYes bool) error {
	return runPacman(assumeYes, []string{"-Syu"})
}

// PacmanHasTool reports whether the package of a `system` tool is installed.
func PacmanHasTool(tool registry.Tool) (bool, error) { return PacmanHas(systemPkg(tool)) }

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

// InRepos reports whether pacman can install all of names: packages, groups, or
// something a package provides.
func InRepos(names ...string) (bool, error) {
	// -dd: only the name matters here, not its dependencies.
	c := exec.Command("pacman", append([]string{"-Spdd", "--print-format", "%n", "--"}, names...)...)
	c.Env = append(os.Environ(), "LC_ALL=C")
	out, err := c.CombinedOutput()
	if err == nil {
		return true, nil
	}
	if strings.Contains(string(out), "target not found") {
		return false, nil
	}
	return false, fmt.Errorf("looking up %s with pacman: %w: %s", strings.Join(names, ", "), err, strings.TrimSpace(string(out)))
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
