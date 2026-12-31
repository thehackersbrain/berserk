package installer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/thehackersbrain/berserk/internal/registry"
	"github.com/thehackersbrain/berserk/internal/state"
)

// SameWay reports whether a tool was installed the way it would be now.
func SameWay(recorded state.Entry, tool registry.Tool) bool {
	return recorded.Installer == tool.Installer && recorded.Source == tool.Compiled
}

// Moving reports whether the state has the tool, but installed another way.
func Moving(recorded state.Entry, tool registry.Tool) bool {
	return recorded.Installer != "" && !SameWay(recorded, tool)
}

// Wanted is the tool the way an update has to leave it: compiled if the user
// chose that, unless its entry can't do it any more.
func Wanted(tool registry.Tool, recorded state.Entry) registry.Tool {
	if recorded.Source {
		return tool.FromSource()
	}
	return tool
}

// Method says how a tool is installed.
func Method(tool registry.Tool) string { return method(tool.Installer, tool.Compiled) }

// RecordedMethod says how it was installed.
func RecordedMethod(e state.Entry) string { return method(e.Installer, e.Source) }

func method(installer string, compiled bool) string {
	if compiled {
		return installer + ", from source"
	}
	return installer
}

// AsRecorded is the tool the way the state says it was installed, for removing
// it after its catalog entry has moved on.
func AsRecorded(tool registry.Tool, recorded state.Entry) registry.Tool {
	if tool.Entry != nil {
		tool = *tool.Entry
	}
	tool = Wanted(tool, recorded)
	tool.Installer = recorded.Installer
	tool.Steps = nil
	if recorded.Package != "" {
		tool.Package = recorded.Package
	}
	return tool
}

// replace installs a tool that was installed another way before, and then
// removes the old copy: it could hide the new one in PATH. When the new install
// fails, the old copy stays.
//
// Both can use the same path. Some installers refuse to overwrite a command that
// isn't theirs, and removing the old copy must not take the new command along.
// So the old one makes room during the install, and comes back for its removal.
func replace(tool registry.Tool, opts Options) (from Upstream, err error) {
	recorded := opts.Recorded
	old := AsRecorded(tool, recorded)
	recorded = details(old, recorded, opts)

	dirs, err := binDirs(tool, opts.InstallDir, nil)
	if err != nil {
		return from, err
	}
	inTheWay := func(file string) bool {
		// Custom steps can write anywhere.
		return tool.Installer == "custom" || slices.ContainsFunc(dirs, func(d string) bool {
			return d == filepath.Dir(file) || sameFile(d, filepath.Dir(file))
		})
	}

	var bins []string
	if old.Installer != "system" {
		bins = slices.DeleteFunc(slices.Clone(recorded.Bins), func(f string) bool { return !inTheWay(f) })
	}
	links := map[string]string{}
	for _, link := range recorded.Links {
		if to, err := os.Readlink(link); err == nil && inTheWay(link) && slices.Contains(recorded.Bins, to) {
			links[link] = to
		}
	}
	undo := func() {
		for _, b := range bins {
			if exists(aside(b)) {
				warnIf(move(aside(b), b))
			}
		}
		for link, to := range links {
			if !exists(link) {
				warnIf(makeLink(to, link))
			}
		}
	}

	for _, b := range bins {
		// One that's aside already is from an install that was interrupted.
		if exists(b) && !exists(aside(b)) {
			if err := move(b, aside(b)); err != nil {
				undo()
				return from, fmt.Errorf("making room for the new %s: %w", filepath.Base(b), err)
			}
		}
	}
	for link := range links {
		if err := removeFiles([]string{link}); err != nil {
			undo()
			return from, fmt.Errorf("making room for the new %s: %w", filepath.Base(link), err)
		}
	}

	before := map[string]os.FileInfo{}
	for _, f := range recorded.Files {
		if info, err := os.Lstat(f); err == nil {
			before[f] = info
		}
	}
	if from, err = install(tool, opts); err == nil {
		_, err = CheckBins(tool, opts.InstallDir)
	}
	if err != nil {
		undo()
		return from, err
	}

	if old.Installer == "system" {
		needed, err := neededByOthers(recorded.Package)
		if err != nil {
			return from, fmt.Errorf("installed, but the old copy from pacman is still there: %w", err)
		}
		if needed {
			fmt.Fprintf(os.Stderr, "  %s: pacman's copy stays too, because other packages need it\n", tool.Name)
			return from, nil
		}
	}

	// A menu entry that the new install wrote again is its own now.
	recorded.Files = slices.DeleteFunc(slices.Clone(recorded.Files), func(f string) bool {
		was, now := before[f], os.FileInfo(nil)
		if info, err := os.Lstat(f); err == nil {
			now = info
		}
		return was == nil || now == nil || !os.SameFile(was, now) || !was.ModTime().Equal(now.ModTime())
	})

	// Swap them for the removal.
	var replaced []string
	for _, b := range bins {
		if !exists(aside(b)) {
			continue
		}
		if exists(b) {
			if err := move(b, fresh(b)); err != nil {
				return from, err
			}
			replaced = append(replaced, b)
		}
		if err := move(aside(b), b); err != nil {
			return from, err
		}
	}
	err = removeOld(tool, old, recorded, replaced, opts)
	for _, b := range replaced {
		if err := move(fresh(b), b); err != nil {
			return from, err
		}
	}
	if err != nil {
		return from, fmt.Errorf("installed, but the old copy (%s) is still there: %w", old.Installer, err)
	}
	return from, nil
}

// removeOld removes the copy that recorded describes. replaced are the files of
// it that the new install wrote again; they're about to be overwritten.
func removeOld(tool, old registry.Tool, recorded state.Entry, replaced []string, opts Options) error {
	if old.Installer == "custom" && len(old.RemoveSteps) == 0 {
		var left []string
		for _, b := range recorded.Bins {
			if exists(b) && !slices.Contains(replaced, b) {
				left = append(left, b)
			}
		}
		if len(left) > 0 {
			fmt.Fprintf(os.Stderr, "  %s: the old copy came from an install script, and berserk can't tell how to remove it; delete it by hand: %s\n", tool.Name, strings.Join(left, ", "))
		}
		return nil
	}
	err := removeAs(old, recorded, opts)
	if errors.Is(err, ErrNotInstalled) {
		if opts.Recorded.Updated.IsZero() {
			// berserk 0.6 or older didn't note its name.
			fmt.Fprintf(os.Stderr, "  %s: couldn't find the old copy to remove it (it was installed with %s)\n", tool.Name, old.Installer)
		}
		return nil
	}
	return err
}

// aside is where a command waits while its replacement is installed, and fresh
// where the replacement waits while the old one is removed.
func aside(file string) string { return hidden(file, "old") }
func fresh(file string) string { return hidden(file, "new") }

func hidden(file, what string) string {
	return filepath.Join(filepath.Dir(file), "."+filepath.Base(file)+".berserk-"+what)
}

// move renames a file within its folder, with sudo where that's root's.
func move(from, to string) error {
	err := os.Rename(from, to)
	if errors.Is(err, os.ErrPermission) {
		return runCmd("sudo", "mv", "-fT", "--", from, to)
	}
	return err
}

func warnIf(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "  putting the old copy back: %v\n", err)
	}
}
