package installer

import (
	"fmt"
	"os"
	"slices"

	"github.com/thehackersbrain/berserk/internal/registry"
)

// Pipx installs a tool. `pipx install` does nothing when it already has a
// package by that name, even one from another source, and exits 0. So if it
// didn't install anything, the tool is replaced with what the catalog asks for.
func Pipx(tool registry.Tool, installedBefore bool) error {
	before, err := pipxApps()
	if err != nil {
		return err
	}
	if err := pipxInstall(tool, false); err != nil {
		return err
	}
	after, err := pipxApps()
	if err != nil {
		return err
	}
	// Other installs may be running, so only this tool's source counts.
	if slices.ContainsFunc(after, func(a pipxApp) bool {
		return a.from(tool) && !slices.ContainsFunc(before, func(b pipxApp) bool {
			return b.name == a.name && b.written == a.written
		})
	}) {
		return nil
	}
	if !installedBefore {
		fmt.Fprintf(os.Stderr, "  pipx already has a %s that was installed by hand; replacing it with the catalog's\n", tool.Name)
	}
	return pipxInstall(tool, true)
}

// PipxReinstall forces pipx to replace an existing install. Used by Update so
// `berserk update <pipx-tool>` doesn't crash on "already installed".
func PipxReinstall(tool registry.Tool) error {
	return pipxInstall(tool, true)
}

// pipxSource is what pipx installs from. Repo always means a GitHub owner/name
// pair, Package a PyPI distribution name. With neither, it's the tool's own
// name, as a PyPI lookup.
func pipxSource(tool registry.Tool) string {
	switch {
	case tool.Repo != "":
		return "git+https://github.com/" + tool.Repo
	case tool.Package != "":
		return tool.Package
	default:
		return tool.Name
	}
}

func pipxInstall(tool registry.Tool, force bool) error {
	args := []string{"install"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, pipxSource(tool))
	if tool.PythonVersion != "" {
		args = append(args, "--python", "python"+tool.PythonVersion)
	}

	return runCmd("pipx", args...)
}

// UpdatePipx upgrades everything pipx has, except the packages in skip. Those
// from git belong there: it goes by their version number, and misses commits.
func UpdatePipx(skip []string) error {
	args := []string{"upgrade-all"}
	if len(skip) > 0 {
		args = append(append(args, "--skip"), skip...)
	}
	return runCmd("pipx", args...)
}
