package installer

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/thehackersbrain/berserk/internal/registry"
)

// CheckBins looks for the commands a tool's catalog entry promises, right after
// it was installed or updated. A missing one is an error. The notes are about
// commands that are there, but that the user's shell won't find, or not first.
func CheckBins(tool registry.Tool, installDir string) (notes []string, err error) {
	if len(tool.Bins) == 0 {
		return nil, nil
	}
	path := pathDirs()
	dirs, err := binDirs(tool, installDir, path)
	if err != nil {
		return nil, fmt.Errorf("checking the installed commands: %w", err)
	}
	var missing []string
	for _, bin := range tool.Bins {
		found := findBins(bin, dirs)
		if len(found) == 0 {
			missing = append(missing, bin)
			continue
		}
		inPath := findBins(bin, path)
		switch {
		case len(inPath) == 0:
			notes = append(notes, fmt.Sprintf("%s is in %s, which isn't in your PATH; `berserk doctor` can add the usual folders", bin, filepath.Dir(found[0])))
		case !sameFile(inPath[0], found[0]):
			notes = append(notes, fmt.Sprintf("typing %s runs %s, not the new %s", bin, inPath[0], found[0]))
		case tool.Installer == "custom" && len(found) > 1:
			// The steps could have written either.
			notes = append(notes, fmt.Sprintf("there's more than one %s: typing it runs %s, not %s", bin, found[0], found[1]))
		}
	}
	if len(missing) > 0 {
		where := "in " + strings.Join(dirs, " or ")
		if tool.Installer == "custom" || tool.Installer == "system" {
			where = "in PATH"
		}
		return nil, fmt.Errorf("the install finished, but %s isn't %s", strings.Join(missing, ", "), where)
	}
	return notes, nil
}

// binDirs is where a tool's installer puts its commands. Pacman packages and
// custom steps can use any folder, so those are looked for in PATH too.
func binDirs(tool registry.Tool, installDir string, path []string) ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	local := filepath.Join(home, ".local/bin")
	cargo := filepath.Join(home, ".cargo/bin")

	switch tool.Installer {
	case "pipx":
		if dir := os.Getenv("PIPX_BIN_DIR"); dir != "" {
			return []string{dir}, nil
		}
		return []string{local}, nil
	case "npm":
		return []string{local}, nil
	case "cargo":
		if dir := os.Getenv("CARGO_INSTALL_ROOT"); dir != "" {
			return []string{filepath.Join(dir, "bin")}, nil
		}
		if dir := os.Getenv("CARGO_HOME"); dir != "" {
			return []string{filepath.Join(dir, "bin")}, nil
		}
		return []string{cargo}, nil
	case "go":
		// Asking go covers what `go env -w` changed.
		out, err := exec.Command("go", "env", "GOBIN", "GOPATH").Output()
		if err != nil {
			return nil, fmt.Errorf("go env: %w", err)
		}
		gobin, gopath, _ := strings.Cut(strings.TrimSuffix(string(out), "\n"), "\n")
		if gobin == "" {
			gobin = filepath.Join(filepath.SplitList(gopath)[0], "bin")
		}
		return []string{gobin}, nil
	case "gem":
		out, err := exec.Command("gem", "env", "user_gemhome").Output()
		if err != nil {
			return nil, fmt.Errorf("gem env: %w", err)
		}
		return []string{filepath.Join(strings.TrimSpace(string(out)), "bin")}, nil
	case "binary":
		if installDir == "" {
			installDir = "/usr/local/bin"
		}
		return []string{installDir}, nil
	case "git":
		return []string{GitBinDir}, nil
	case "system":
		return append([]string{filepath.Join(SystemPrefix, "bin")}, path...), nil
	default:
		return append(path[:len(path):len(path)], local, filepath.Join(home, "go/bin"), cargo), nil
	}
}

func pathDirs() []string {
	var dirs []string
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(d) {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// findBins returns every different copy of a command in dirs, in that order.
func findBins(name string, dirs []string) []string {
	var found []string
next:
	for _, d := range dirs {
		p := filepath.Join(d, name)
		if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() || fi.Mode()&0o111 == 0 {
			continue
		}
		for _, f := range found {
			if sameFile(f, p) {
				continue next
			}
		}
		found = append(found, p)
	}
	return found
}

// sameFile follows links, so /bin/x and /usr/bin/x are one file.
func sameFile(a, b string) bool {
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}
