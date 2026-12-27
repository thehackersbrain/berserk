package installer

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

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
		// pipx downloads it if it isn't installed.
		args = append(args, "--python", "python"+tool.PythonVersion, "--fetch-python=missing")
	}
	for _, dep := range tool.PipDeps {
		args = append(args, "--preinstall", dep)
	}
	install := func() error { return runCmd("pipx", args...) }

	// With --force, pipx ignores --python and keeps the venv's Python.
	if app, wrong := pipxOnWrongPython(tool); force && wrong {
		return withoutVenv(app.venv, install)
	}
	return install()
}

// withoutVenv runs install with a venv out of the way, and puts it back if that
// fails. It waits outside of pipx's folder for venvs, where pipx would take it
// for a tool.
func withoutVenv(venv string, install func() error) error {
	old := filepath.Join(filepath.Dir(filepath.Dir(venv)), "."+filepath.Base(venv)+".berserk-old")
	if err := os.RemoveAll(old); err != nil { // from an install that was interrupted
		return err
	}
	if err := os.Rename(venv, old); err != nil {
		return err
	}
	if err := install(); err != nil {
		return errors.Join(err, os.RemoveAll(venv), os.Rename(old, venv))
	}
	return os.RemoveAll(old)
}

// pipxOnWrongPython looks for the tool's venv, and reports whether it has
// another Python than the catalog asks for.
func pipxOnWrongPython(tool registry.Tool) (pipxApp, bool) {
	if tool.PythonVersion == "" {
		return pipxApp{}, false
	}
	apps, err := pipxApps()
	if err != nil {
		return pipxApp{}, false // the install itself will say what's wrong
	}
	// One by the same name can be from another source.
	name := pyName(cmp.Or(tool.Package, tool.Name))
	i := slices.IndexFunc(apps, func(a pipxApp) bool { return a.from(tool) || pyName(a.name) == name })
	if i < 0 || strings.HasPrefix(apps[i].python+".", "Python "+tool.PythonVersion+".") {
		return pipxApp{}, false
	}
	return apps[i], true
}

// NewPython reports whether a pipx tool has to be installed again to get the
// Python its catalog entry asks for: `pipx upgrade-all` keeps the one it has.
func NewPython(tool registry.Tool) (from, to Upstream, needed bool) {
	if tool.Installer != "pipx" {
		return from, to, false
	}
	app, wrong := pipxOnWrongPython(tool)
	return Upstream{Version: app.python}, Upstream{Version: "Python " + tool.PythonVersion}, wrong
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
