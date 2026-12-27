package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/thehackersbrain/berserk/internal/registry"
	"github.com/thehackersbrain/berserk/internal/state"
)

// ErrNotInstalled means there was nothing to remove.
var ErrNotInstalled = errors.New("it isn't installed")

// Remove uninstalls a tool. What the state recorded about it goes first,
// because its catalog entry may have changed since. If the entry is gone or uses
// another installer now, tool has only its name and the recorded installer.
// recorded is empty for a tool that isn't in the
// state, and has only the installer when berserk 0.6 or older installed it.
func Remove(tool registry.Tool, recorded state.Entry, opts Options) error {
	e := recorded
	if e.Updated.IsZero() {
		var err error
		if e, err = Inspect(tool, opts); err != nil {
			e.Package = legacyPackage(tool, e.Package)
		}
	}

	switch tool.Installer {
	case "pipx":
		return removePipx(e.Package)
	case "cargo":
		if _, _, err := cargoInstalled(e.Package); err != nil {
			return err
		}
		return runCmd("cargo", "uninstall", e.Package)
	case "go":
		if len(e.Bins) == 0 { // built before Go stamped the package, or under another path
			dirs, err := binDirs(tool, "", nil)
			if err != nil {
				return err
			}
			e.Bins = []string{filepath.Join(dirs[0], tool.Name)}
		}
		return removeFiles(e.Bins)
	case "gem":
		return removeGem(e.Package)
	case "npm":
		return npmRemove(e.Package)
	case "binary":
		if len(e.Bins) == 0 {
			e.Bins = []string{filepath.Join(opts.InstallDir, tool.Name)}
		}
		return removeFiles(e.Bins)
	case "system":
		return removeSystem(e.Package, opts.AssumeYes)
	case "git":
		return gitRemove(tool.Name, e.Bins)
	case "custom":
		return removeCustom(tool, e.Bins, recorded.Installer != "", opts)
	}
	return fmt.Errorf("cannot remove %s (installer: %s)", tool.Name, tool.Installer)
}

// legacyPackage guesses a package name when neither the state nor the
// installer could tell.
func legacyPackage(tool registry.Tool, found string) string {
	switch {
	case found != "":
		return found
	case tool.Package != "":
		return tool.Package
	default:
		return tool.Name
	}
}

// removeCustom runs a custom tool's remove_steps. bins are the commands that
// were recorded; the catalog may name some since.
func removeCustom(tool registry.Tool, bins []string, recorded bool, opts Options) error {
	known := len(bins) > 0 || len(tool.Bins) > 0
	if len(bins) == 0 {
		now, err := Inspect(tool, opts)
		if err != nil {
			return err
		}
		bins = now.Bins
	}
	left := slices.DeleteFunc(slices.Clone(bins), func(f string) bool {
		_, err := os.Lstat(f)
		return errors.Is(err, fs.ErrNotExist)
	})
	gone := len(left) == 0 && (known || !recorded)
	switch {
	case gone && (!recorded || len(tool.RemoveSteps) == 0):
		return ErrNotInstalled
	case len(tool.RemoveSteps) == 0:
		what := "what its install script put on your system"
		if len(left) > 0 {
			what = strings.Join(left, ", ") + " and anything else its install script made"
		}
		return fmt.Errorf("the catalog doesn't say how to remove it; delete it by hand: %s", what)
	}
	if err := runSteps(tool.Name, tool.RemoveSteps, "removal"); err != nil {
		if gone { // the steps may well trip over what isn't there
			return ErrNotInstalled
		}
		return err
	}
	for _, f := range left {
		if _, err := os.Lstat(f); err == nil {
			return fmt.Errorf("its remove steps finished, but %s is still there", f)
		}
	}
	return nil
}

func removePipx(venv string) error {
	apps, err := pipxApps()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(apps, func(a pipxApp) bool { return a.name == venv }) {
		return ErrNotInstalled
	}
	return runCmd("pipx", "uninstall", venv)
}

// removeGem removes every version, because updates leave the old ones behind.
// Without --all gem asks which, and exits 0 with nothing removed.
func removeGem(name string) error {
	home, err := output("gem", "env", "user_gemhome")
	if err != nil {
		return err
	}
	// Ruby from pacman brings gems of its own, so only the user's count.
	if specs, _ := filepath.Glob(filepath.Join(home, "specifications", name+"-[0-9]*.gemspec")); len(specs) == 0 {
		return ErrNotInstalled
	}
	return runCmd("gem", "uninstall", "--all", "--executables", name)
}

func removeSystem(pkg string, assumeYes bool) error {
	// -Rns also removes dependencies nothing else needs (-s), and doesn't keep
	// copies of the package's config files (-n).
	err := runPacman(assumeYes, []string{"-Rns"}, pkg)
	if err == nil {
		return nil
	}
	if has, hasErr := PacmanHas(pkg); hasErr == nil && !has {
		return ErrNotInstalled
	}
	return err
}

// removeFiles deletes a tool's commands, with sudo where the folder is root's.
func removeFiles(files []string) error {
	found := false
	for _, f := range files {
		if _, err := os.Lstat(f); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		found = true
		err := os.Remove(f)
		if errors.Is(err, fs.ErrPermission) {
			err = runCmd("sudo", "rm", "-f", "--", f)
		}
		if err != nil {
			return err
		}
	}
	if !found {
		return ErrNotInstalled
	}
	return nil
}
