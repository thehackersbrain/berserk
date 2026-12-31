package installer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/thehackersbrain/berserk/internal/registry"
	"github.com/thehackersbrain/berserk/internal/state"
)

// ShareDir is where the menu entries and icons of AppImages go. A variable so
// tests can replace it.
var ShareDir = "/usr/local/share"

// iconDir is where an AppImage keeps the icons that menus look for by size.
const iconDir = "usr/share/icons/hicolor"

// isAppImage looks at the file itself, because it's installed without the
// .AppImage in its name. Type 2, the only one still made, can unpack itself.
func isAppImage(file string) bool {
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close() //nolint:errcheck
	head := make([]byte, 11)
	_, err = f.ReadAt(head, 0)
	return err == nil && bytes.HasPrefix(head, []byte("\x7fELF")) && bytes.HasSuffix(head, []byte("AI\x02"))
}

// LacksMenu reports whether a recorded tool is an AppImage without files for the
// menu. berserk 0.8 didn't install them.
func LacksMenu(tool registry.Tool, e state.Entry) bool {
	return tool.Installer == "binary" && SameWay(e, tool) && len(e.Files) == 0 && len(e.Bins) == 1 && isAppImage(appImageOf(e))
}

// appImageOf is where the program of a tool with one command is.
func appImageOf(e state.Entry) string {
	if len(e.Programs) > 0 {
		return e.Programs[0]
	}
	return e.Bins[0]
}

// AddMenu installs the menu entry and icons that a tool's AppImage brings, and
// returns their paths: none if it has no menu entry.
func AddMenu(e state.Entry) ([]string, error) {
	tmp, err := os.MkdirTemp("", "berserk-menu-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck
	image, err := newAppDir(e, tmp)
	if err != nil {
		return nil, err
	}
	share := filepath.Join(tmp, "share")
	files, err := image.menu(share)
	if err != nil || len(files) == 0 {
		return nil, err
	}

	for i, f := range files {
		files[i] = filepath.Join(ShareDir, f)
		// Everyone can read these and new folders, whatever the umask.
		cmd := []string{"install", "-D", "-m", "0644", filepath.Join(share, f), files[i]}
		if !canWrite(filepath.Dir(files[i])) {
			cmd = append([]string{"sudo"}, cmd...)
		}
		if err := runCmd(cmd[0], cmd[1:]...); err != nil {
			removeMenu(files[:i]) //nolint:errcheck // the first error says more
			return nil, err
		}
	}
	refreshMenu()
	return files, nil
}

// removeMenu deletes what AddMenu installed. What's gone already is fine.
func removeMenu(files []string) error {
	if len(files) == 0 {
		return nil
	}
	if err := removeFiles(files); err != nil && !errors.Is(err, ErrNotInstalled) {
		return err
	}
	refreshMenu()
	return nil
}

// refreshMenu updates the lists of file types and icons. The menu entry itself
// works without them, so a failure doesn't matter.
func refreshMenu() {
	run := func(dir, name string, args ...string) {
		if _, err := exec.LookPath(name); err != nil {
			return
		}
		if !canWrite(dir) {
			name, args = "sudo", append([]string{name}, args...)
		}
		runCmd(name, args...) //nolint:errcheck
	}
	if apps := filepath.Join(ShareDir, "applications"); exists(apps) {
		run(apps, "update-desktop-database", "-q", apps)
	}
	// Without a cache, programs look in the folder. An old one hides new icons.
	if icons := filepath.Join(ShareDir, "icons/hicolor"); exists(filepath.Join(icons, "icon-theme.cache")) {
		run(icons, "gtk-update-icon-cache", "-qft", icons)
	}
}

// appDir is what was unpacked from an AppImage so far.
type appDir struct {
	image string // the AppImage
	bin   string // the command that starts it
	tmp   string // where it unpacks to
	root  string // tmp/squashfs-root
}

func newAppDir(e state.Entry, tmp string) (appDir, error) {
	tmp, err := filepath.EvalSymlinks(tmp) // file compares paths with it
	return appDir{image: appImageOf(e), bin: e.Bins[0], tmp: tmp, root: filepath.Join(tmp, "squashfs-root")}, err
}

// unpack has the AppImage unpack the files that fit pattern. It does that
// itself, without FUSE. A * also matches slashes.
func (a appDir) unpack(pattern string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.image, "--appimage-extract", pattern)
	cmd.Dir = a.tmp
	cmd.WaitDelay = time.Second
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("unpacking %s: %w: %s", pattern, err, bytes.TrimSpace(out))
	}
	return nil
}

// file returns the path of an unpacked file, or "". Many are links to a file
// that has to be unpacked too. None may lead out of the AppImage.
func (a appDir) file(name string) string {
	for range 5 {
		path := filepath.Join(a.root, name)
		if real, err := filepath.EvalSymlinks(path); err == nil {
			if info, err := os.Stat(real); err != nil || !info.Mode().IsRegular() || !strings.HasPrefix(real, a.root+"/") {
				return ""
			}
			return real
		}
		to, err := os.Readlink(path)
		if err != nil || filepath.IsAbs(to) {
			return ""
		}
		name = filepath.Join(filepath.Dir(name), to)
		if !filepath.IsLocal(name) || a.unpack(name) != nil {
			return ""
		}
	}
	return ""
}

// menu puts the menu entry and its icons in share, laid out like /usr/share, and
// returns their paths in there.
func (a appDir) menu(share string) (files []string, err error) {
	if err := a.unpack("*.desktop"); err != nil {
		return nil, err
	}
	found, err := filepath.Glob(filepath.Join(a.root, "*.desktop"))
	if err != nil || len(found) == 0 {
		return nil, err
	}
	name := filepath.Base(found[0])
	entry, err := os.ReadFile(a.file(name))
	if err != nil {
		return nil, fmt.Errorf("its menu entry %s can't be read: %w", name, err)
	}
	text, icon := menuEntry(string(entry), a.bin)

	add := func(file string, data []byte) error {
		dest := filepath.Join(share, file)
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		files = append(files, file)
		return os.WriteFile(dest, data, 0o644)
	}
	if err := add(filepath.Join("applications", name), []byte(text)); err != nil {
		return nil, err
	}
	for dest, from := range a.icons(icon) {
		data, err := os.ReadFile(from)
		if err != nil {
			return nil, err
		}
		if err := add(dest, data); err != nil {
			return nil, err
		}
	}
	slices.Sort(files)
	return files, nil
}

// icons finds the icon in every size: where it goes below /usr/share, and where
// it's now. An AppImage without sizes has only one, in its top folder.
func (a appDir) icons(name string) map[string]string {
	found := map[string]string{}
	if name == "" {
		return found
	}
	if a.unpack(iconDir+"/*") == nil {
		for _, ext := range []string{".png", ".svg"} {
			paths, _ := filepath.Glob(filepath.Join(a.root, iconDir, "*/apps", name+ext)) //nolint:errcheck // a bad pattern finds nothing
			for _, p := range paths {
				rel := strings.TrimPrefix(p, a.root+"/")
				if real := a.file(rel); real != "" {
					found[strings.TrimPrefix(rel, "usr/share/")] = real
				}
			}
		}
	}
	for _, ext := range []string{".png", ".svg"} {
		if len(found) > 0 {
			break
		}
		if a.unpack(name+ext) == nil {
			if real := a.file(name + ext); real != "" {
				found["pixmaps/"+name+ext] = real
			}
		}
	}
	return found
}

// menuEntry makes a menu entry from inside an AppImage start the installed
// command, and returns the name of its icon. The rest stays as upstream wrote it.
func menuEntry(text, bin string) (entry, icon string) {
	if strings.ContainsAny(bin, " \t\"'\\") {
		bin = `"` + strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`).Replace(bin) + `"`
	}
	var lines []string
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n")
		key, value, _ := strings.Cut(line, "=")
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "Exec":
			line = "Exec=" + bin + arguments(value)
		case "Icon":
			if icon == "" {
				icon = filepath.Base(value)
				for _, ext := range []string{".png", ".svg"} {
					icon = strings.TrimSuffix(icon, ext)
				}
				line = "Icon=" + icon
			}
		case "TryExec", "DBusActivatable": // both need files that aren't there
			continue
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n") + "\n", icon
}

// arguments returns what follows the program in an Exec line, with the space
// before it.
func arguments(exec string) string {
	if rest, ok := strings.CutPrefix(exec, `"`); ok {
		if _, args, ok := strings.Cut(rest, `"`); ok {
			return args
		}
		return ""
	}
	if i := strings.IndexAny(exec, " \t"); i >= 0 {
		return exec[i:]
	}
	return ""
}
