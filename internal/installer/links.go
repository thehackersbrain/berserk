package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/thehackersbrain/berserk/internal/registry"
	"github.com/thehackersbrain/berserk/internal/state"
)

// RootBinDir is where sudo looks for commands besides pacman's /usr/bin, so
// that's where the ones from the home directory get a link. A variable so tests
// can replace it.
var RootBinDir = "/usr/local/bin"

// LinkForRoot makes the links that a tool with `root` needs, and deletes the
// ones it no longer does. e is what's installed now, prev what the state had
// before. It returns every link that's berserk's afterwards, also with an error.
func LinkForRoot(tool registry.Tool, e, prev state.Entry) (links []string, err error) {
	targets := append(slices.Clone(e.Bins), prev.Bins...)
	// Only a link that berserk made and that nobody changed since.
	ours := func(link string) bool {
		to, err := os.Readlink(link)
		return err == nil && slices.Contains(prev.Links, link) && slices.Contains(targets, to)
	}

	var errs []error
	if tool.Root {
		for _, bin := range e.Bins {
			name := filepath.Base(bin)
			if sudoFinds(filepath.Dir(bin)) || !slices.Contains(tool.Bins, name) {
				continue
			}
			link := filepath.Join(RootBinDir, name)
			if to, err := os.Readlink(link); err == nil && to == bin {
				links = append(links, link)
				continue
			}
			if exists(link) && !ours(link) {
				errs = append(errs, fmt.Errorf("installed, but %s isn't berserk's, so `sudo %s` runs that one", link, name))
				continue
			}
			if err := makeLink(bin, link); err != nil {
				errs = append(errs, fmt.Errorf("installed, but `sudo %s` won't find it: %w", name, err))
				continue
			}
			links = append(links, link)
		}
	}
	for _, link := range prev.Links {
		if slices.Contains(links, link) || !ours(link) {
			continue
		}
		if err := removeFiles([]string{link}); err != nil {
			errs = append(errs, err)
			links = append(links, link) // to try again
		}
	}
	return links, errors.Join(errs...)
}

// NeedsRootToLink reports whether LinkForRoot will run sudo, as far as can be
// told beforehand.
func NeedsRootToLink(tool registry.Tool, recorded state.Entry) bool {
	want := 0
	if tool.Root && tool.Installer != "binary" && tool.Installer != "system" {
		want = len(tool.Bins)
	}
	return want != len(recorded.Links) && !canWrite(RootBinDir)
}

// sudoFinds reports whether sudo looks in dir on its own.
func sudoFinds(dir string) bool {
	for _, d := range []string{RootBinDir, filepath.Join(filepath.Dir(RootBinDir), "sbin"), filepath.Join(SystemPrefix, "bin")} {
		if d == dir || sameFile(d, dir) {
			return true
		}
	}
	return false
}

func makeLink(target, link string) error {
	if !canWrite(filepath.Dir(link)) {
		return runCmd("sudo", "ln", "-sfn", "--", target, link)
	}
	if err := os.Remove(link); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Symlink(target, link)
}

// exists counts a broken link too.
func exists(file string) bool {
	_, err := os.Lstat(file)
	return err == nil
}
