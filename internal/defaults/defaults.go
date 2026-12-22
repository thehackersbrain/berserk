// Package defaults keeps config files that programs only ever read from the
// home up to date with the system's defaults, as long as the user hasn't
// edited them.
//
// qt5ct and qt6ct have no live system default: a home gets one copy, from
// /etc/skel or from the Qt plugin (which copies /etc/xdg), and a later package
// update never reaches it. Refresh records the default each file matches. When
// that default changes and the file is still as recorded, it's replaced.
package defaults

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// File is one config file and the system defaults it may have come from.
type File struct {
	Path    string   // relative to the config home
	Sources []string // absolute
}

// Files are the config files Refresh looks after.
var Files = []File{
	{"qt5ct/qt5ct.conf", []string{"/etc/skel/.config/qt5ct/qt5ct.conf", "/etc/xdg/qt5ct/qt5ct.conf"}},
	{"qt6ct/qt6ct.conf", []string{"/etc/skel/.config/qt6ct/qt6ct.conf", "/etc/xdg/qt6ct/qt6ct.conf"}},
}

// record is the default a file was last seen to match.
type record struct {
	Source string `yaml:"source"`
	Hash   string `yaml:"hash"`
}

// Refresh updates the files under configHome that are still an unedited copy
// of an older default, and returns their paths. Its records are in statePath.
func Refresh(files []File, configHome, statePath string) ([]string, error) {
	records := map[string]record{}
	b, err := os.ReadFile(statePath)
	switch {
	case err == nil:
		if err := yaml.Unmarshal(b, &records); err != nil {
			return nil, fmt.Errorf("reading %s: %w", statePath, err)
		}
		if records == nil {
			records = map[string]record{}
		}
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}

	var updated []string
	var errs []error
	changed := false
	for _, f := range files {
		target := filepath.Join(configHome, f.Path)
		old, known := records[f.Path]
		rec, replaced, err := refreshOne(f, target, old, known)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if replaced {
			updated = append(updated, target)
		}
		if rec != old {
			records[f.Path] = rec
			changed = true
		}
	}
	if changed {
		if out, err := yaml.Marshal(records); err != nil {
			errs = append(errs, err)
		} else if err := writeFile(statePath, out, 0o600); err != nil {
			errs = append(errs, err)
		}
	}
	return updated, errors.Join(errs...)
}

func refreshOne(f File, target string, old record, known bool) (record, bool, error) {
	info, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return old, false, nil
	}
	if err != nil {
		return old, false, err
	}
	if !info.Mode().IsRegular() {
		return old, false, nil // a symlink: managed by the user's dotfiles
	}
	current, err := os.ReadFile(target)
	if err != nil {
		return old, false, err
	}
	have := hash(current)

	if known && have == old.Hash {
		def, err := os.ReadFile(old.Source)
		if errors.Is(err, fs.ErrNotExist) {
			return old, false, nil
		}
		if err != nil {
			return old, false, err
		}
		if hash(def) == have {
			return old, false, nil
		}
		if err := writeFile(target, def, info.Mode().Perm()); err != nil {
			return old, false, err
		}
		return record{old.Source, hash(def)}, true, nil
	}

	for _, src := range f.Sources {
		def, err := os.ReadFile(src)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return old, false, err
		}
		if hash(def) == have {
			return record{src, have}, false, nil
		}
	}
	return old, false, nil // edited: it's the user's
}

// hash ignores the [SettingsWindow] section: qt5ct and qt6ct save their own
// window's position there when closed, which isn't an edit.
func hash(b []byte) string {
	h := sha256.New()
	skip := false
	for _, line := range bytes.Split(b, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if bytes.HasPrefix(line, []byte("[")) {
			skip = bytes.Equal(line, []byte("[SettingsWindow]"))
		}
		if skip || len(line) == 0 {
			continue
		}
		h.Write(line)         //nolint:errcheck
		h.Write([]byte{'\n'}) //nolint:errcheck
	}
	return hex.EncodeToString(h.Sum(nil))
}

// writeFile replaces path in one step, so a crash never leaves half a file.
func writeFile(path string, b []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".berserk-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), mode)
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
