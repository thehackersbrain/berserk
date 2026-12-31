package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/thehackersbrain/berserk/internal/registry"
	"github.com/thehackersbrain/berserk/internal/state"
)

// ErrNotInstalled means there was nothing to remove.
var ErrNotInstalled = errors.New("it isn't installed")

// Remove uninstalls a tool, and its links for sudo. What the state recorded about
// it goes first, because its catalog entry may have changed since; see
// AsRecorded. recorded is empty for a tool that isn't in the state, and has only
// the installer when berserk 0.6 or older installed it.
func Remove(tool registry.Tool, recorded state.Entry, opts Options) error {
	opts.Recorded = recorded
	e := details(tool, recorded, opts)
	for _, b := range e.Bins { // left by an install that was interrupted
		if exists(aside(b)) && !exists(b) {
			if err := move(aside(b), b); err != nil {
				return err
			}
		}
	}
	err := removeAs(tool, e, opts)
	if err != nil && !errors.Is(err, ErrNotInstalled) {
		return err
	}
	tool.Root = false
	if _, linkErr := LinkForRoot(tool, state.Entry{}, recorded); linkErr != nil {
		return linkErr
	}
	return err
}

// details fills in what the state didn't record, as well as can be told.
func details(tool registry.Tool, e state.Entry, opts Options) state.Entry {
	if !e.Updated.IsZero() {
		return e
	}
	links := e.Links
	e, err := Inspect(tool, opts)
	e.Links = links
	if err == nil && len(e.Bins) > 0 {
		return e
	}
	if err != nil {
		e.Package = legacyPackage(tool, e.Package)
	}
	switch tool.Installer {
	case "go": // built before Go stamped the package, or under another path
		if dirs, err := binDirs(tool, "", nil); err == nil {
			e.Bins = inDir(dirs[0], binaryBins(tool))
		}
	case "binary":
		e.Bins = inDir(opts.InstallDir, binaryBins(tool))
	case "cargo": // the crate may be named differently from its command
		if crate, ok := cargoCrateWith(binaryBins(tool)); ok {
			e.Package, e.Version = crate.name, crate.version
			e.Bins = nil
			if dirs, err := binDirs(tool, "", nil); err == nil {
				e.Bins = inDir(dirs[0], crate.bins)
			}
		}
	}
	return e
}

func inDir(dir string, names []string) []string {
	files := make([]string, len(names))
	for i, n := range names {
		files[i] = filepath.Join(dir, n)
	}
	return files
}

// removeAs removes what e describes.
func removeAs(tool registry.Tool, e state.Entry, opts Options) error {
	switch tool.Installer {
	case "pipx":
		return removePipx(e.Package)
	case "cargo":
		if _, _, err := cargoInstalled(e.Package); err != nil {
			return err
		}
		return runCmd("cargo", "uninstall", e.Package)
	case "gem":
		return removeGem(e.Package)
	case "npm":
		return npmRemove(e.Package)
	case "go", "binary":
		err := removeFiles(e.Bins)
		if err != nil && !errors.Is(err, ErrNotInstalled) {
			return err
		}
		if err := removePrograms(e.Programs, nil); err != nil {
			return err
		}
		if menuErr := removeMenu(e.Files); menuErr != nil {
			return menuErr
		}
		return err
	case "system":
		return removeSystem(e.Package, opts.AssumeYes)
	case "git":
		return gitRemove(tool.Name, e.Bins)
	case "custom":
		return removeCustom(tool, e.Bins, opts.Recorded.Installer != "", opts)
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
	has, err := userHasGem(name)
	if err != nil {
		return err
	}
	if !has {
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

// neededByOthers reports whether pacman would refuse to remove a package,
// because others depend on it. -p only prints what it would do.
func neededByOthers(pkg string) (bool, error) {
	if exec.Command("pacman", "-Rsp", "--", pkg).Run() == nil {
		return false, nil
	}
	return PacmanHas(pkg)
}
