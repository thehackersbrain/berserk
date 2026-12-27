package installer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/thehackersbrain/berserk/internal/registry"
	"github.com/thehackersbrain/berserk/internal/state"
	"gopkg.in/yaml.v3"
)

// Inspect looks up what an installed tool consists of, for the state: the name
// its installer knows it by, its commands, and its version or commit. With an
// error, the entry has what could be found.
//
// The version of a binary or custom tool isn't on disk; Install and Update add
// it.
func Inspect(tool registry.Tool, opts Options) (state.Entry, error) {
	e := state.Entry{Installer: tool.Installer, Source: tool.Compiled}
	var bins []string
	var err error
	switch tool.Installer {
	case "pipx":
		var app pipxApp
		if app, err = findPipxApp(tool); err == nil {
			e.Package, e.Version, e.Commit, bins = app.name, app.version, app.commit, app.bins
		}
	case "cargo":
		e.Package = cargoCrate(tool)
		e.Version, bins, err = cargoInstalled(e.Package)
	case "go":
		e.Package, _, _ = strings.Cut(goBuildPkg(tool), "@")
		e.Version, bins, err = goInstalled(e.Package)
	case "gem":
		e.Package = gemName(tool)
		e.Version, bins, err = gemInstalled(e.Package)
	case "npm":
		e.Package = npmName(tool)
		e.Version, bins, err = npmInstalled(e.Package)
	case "binary":
		e.Package, bins = tool.Repo, binaryBins(tool)
	case "git":
		e.Package = tool.Repo
		for _, script := range tool.EntryScripts {
			bins = append(bins, shimName(script))
		}
		e.Commit, err = output("git", "-C", gitDest(tool.Name), "rev-parse", "HEAD")
	case "system":
		e.Package = systemPkg(tool) // pacman knows the rest
	case "custom":
		e.Package, bins = tool.Repo, tool.Bins
	}
	if err != nil {
		return e, err
	}
	if len(bins) == 0 {
		return e, nil
	}
	dirs, err := binDirs(tool, opts.InstallDir, pathDirs())
	if err != nil {
		return e, err
	}
	for _, b := range bins {
		if found := findBins(b, dirs); len(found) > 0 {
			e.Bins = append(e.Bins, found[0])
		}
	}
	return e, nil
}

// inspected is what Install and Update return. Not being able to tell the
// details doesn't undo an install that worked.
func inspected(tool registry.Tool, opts Options, from Upstream) state.Entry {
	e, err := Inspect(tool, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "  %s: couldn't find out which version was installed: %v\n", tool.Name, err)
	}
	if from.Version != "" {
		e.Version = from.Version
	}
	if from.Commit != "" {
		e.Commit = from.Commit
	}
	return e
}

func output(name string, args ...string) (string, error) {
	return outputOf(exec.Command(name, args...))
}

func outputOf(cmd *exec.Cmd) (string, error) {
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(ee.Stderr)))
		}
		return "", fmt.Errorf("%s: %w", cmd.Args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

type pipxApp struct {
	name    string // the venv, which is the name pipx uses
	venv    string // its folder
	python  string // "Python 3.14.2"
	source  string // what `pipx install` was given
	version string
	commit  string // for git sources
	bins    []string
	written int64 // when pipx last wrote about it
}

// pipxApps reads the venvs instead of asking `pipx list`, which trips over one
// that another install is still building.
func pipxApps() ([]pipxApp, error) {
	venvs, err := output("pipx", "environment", "--value", "PIPX_LOCAL_VENVS")
	if err != nil {
		return nil, err
	}
	files, err := filepath.Glob(filepath.Join(venvs, "*", "pipx_metadata.json"))
	if err != nil {
		return nil, err
	}
	var apps []pipxApp
	for _, f := range files {
		var meta struct {
			Main struct {
				Package string   `json:"package"`
				Source  string   `json:"package_or_url"`
				Version string   `json:"package_version"`
				Apps    []string `json:"apps"`
			} `json:"main_package"`
			Python string `json:"python_version"`
		}
		data, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(data, &meta) != nil {
			continue // half written, or half removed
		}
		fi, err := os.Stat(f)
		if err != nil {
			continue
		}
		venv := filepath.Dir(f)
		apps = append(apps, pipxApp{
			name:    filepath.Base(venv),
			venv:    venv,
			python:  meta.Python,
			source:  meta.Main.Source,
			version: meta.Main.Version,
			commit:  pipCommit(venv, meta.Main.Package),
			bins:    meta.Main.Apps,
			written: fi.ModTime().UnixNano(),
		})
	}
	return apps, nil
}

// pipCommit returns the commit pip installed a package from, or "" when it
// didn't come from git. Dependencies can come from git as well.
func pipCommit(venv, pkg string) string {
	files, _ := filepath.Glob(filepath.Join(venv, "lib/python*/site-packages/*.dist-info/direct_url.json"))
	for _, f := range files {
		dist, _, _ := strings.Cut(filepath.Base(filepath.Dir(f)), "-")
		if pyName(dist) != pyName(pkg) {
			continue
		}
		var from struct {
			VCS struct {
				Commit string `json:"commit_id"`
			} `json:"vcs_info"`
		}
		if data, err := os.ReadFile(f); err == nil && json.Unmarshal(data, &from) == nil {
			return from.VCS.Commit
		}
	}
	return ""
}

var pySeparators = regexp.MustCompile(`[-_.]+`)

// pyName is how Python compares package names.
func pyName(s string) string { return strings.ToLower(pySeparators.ReplaceAllString(s, "-")) }

func (a pipxApp) from(tool registry.Tool) bool {
	src := pipxSource(tool)
	if tool.Repo != "" {
		return a.source == src
	}
	// A PyPI name, possibly with extras or a version: impacket[ldap]==0.13
	name := src
	if i := strings.IndexAny(name, "[=<>~! "); i > 0 {
		name = name[:i]
	}
	return a.source == src || (pyName(a.name) == pyName(name) && !strings.Contains(a.source, "://"))
}

func findPipxApp(tool registry.Tool) (pipxApp, error) {
	apps, err := pipxApps()
	if err != nil {
		return pipxApp{}, err
	}
	if i := slices.IndexFunc(apps, func(a pipxApp) bool { return a.from(tool) }); i >= 0 {
		return apps[i], nil
	}
	return pipxApp{}, fmt.Errorf("pipx has nothing installed from %s", pipxSource(tool))
}

type crate struct {
	name, version string
	bins          []string
}

// cargoCrates reads `cargo install --list`:
//
//	ripgrep v14.1.0:
//	    rg
func cargoCrates() ([]crate, error) {
	out, err := output("cargo", "install", "--list")
	if err != nil {
		return nil, err
	}
	var all []crate
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, " ") {
			if len(all) > 0 {
				c := &all[len(all)-1]
				c.bins = append(c.bins, strings.TrimSpace(l))
			}
			continue
		}
		if f := strings.Fields(strings.TrimSuffix(l, ":")); len(f) > 1 {
			all = append(all, crate{name: f[0], version: strings.TrimPrefix(f[1], "v")})
		}
	}
	return all, nil
}

func cargoInstalled(name string) (version string, bins []string, err error) {
	all, err := cargoCrates()
	if err != nil {
		return "", nil, err
	}
	for _, c := range all {
		if c.name == name {
			return c.version, c.bins, nil
		}
	}
	return "", nil, fmt.Errorf("cargo doesn't list %s: %w", name, ErrNotInstalled)
}

// cargoCrateWith finds the installed crate that has one of these commands.
func cargoCrateWith(bins []string) (crate, bool) {
	all, _ := cargoCrates()
	for _, c := range all {
		if slices.ContainsFunc(c.bins, func(b string) bool { return slices.Contains(bins, b) }) {
			return c, true
		}
	}
	return crate{}, false
}

// goInstalled looks for the commands built from a package, or from any below it
// for a path ending in /... Go stamps each one with its package and version.
func goInstalled(pkg string) (version string, bins []string, err error) {
	dirs, err := binDirs(registry.Tool{Installer: "go"}, "", nil)
	if err != nil {
		return "", nil, err
	}
	out, err := output("go", "version", "-m", dirs[0])
	if err != nil {
		return "", nil, err
	}
	below, all := strings.CutSuffix(pkg, "/...")
	bin, ours := "", false
	for _, l := range strings.Split(out, "\n") {
		if !strings.HasPrefix(l, "\t") {
			file, _, _ := strings.Cut(l, ": ")
			bin, ours = filepath.Base(file), false
			continue
		}
		f := strings.Fields(l)
		switch {
		case len(f) > 1 && f[0] == "path":
			ours = f[1] == pkg || all && (f[1] == below || strings.HasPrefix(f[1], below+"/"))
			if ours {
				bins = append(bins, bin)
			}
		case len(f) > 2 && f[0] == "mod" && ours:
			version = f[2]
		}
	}
	if len(bins) == 0 {
		return "", nil, fmt.Errorf("nothing in %s was built from %s", dirs[0], pkg)
	}
	return version, bins, nil
}

func gemInstalled(name string) (version string, bins []string, err error) {
	out, err := output("gem", "specification", name)
	if err != nil {
		return "", nil, err
	}
	var spec struct {
		Version struct {
			Version string `yaml:"version"`
		} `yaml:"version"`
		Executables []string `yaml:"executables"`
	}
	if err := yaml.Unmarshal([]byte(out), &spec); err != nil {
		return "", nil, fmt.Errorf("gem specification %s: %w", name, err)
	}
	return spec.Version.Version, spec.Executables, nil
}

func npmInstalled(name string) (version string, bins []string, err error) {
	prefix, err := npmPrefix()
	if err != nil {
		return "", nil, err
	}
	data, err := os.ReadFile(filepath.Join(npmDir(prefix, name), "package.json"))
	if err != nil {
		return "", nil, err
	}
	var pkg struct {
		Version string `json:"version"`
		Bin     any    `json:"bin"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return "", nil, fmt.Errorf("package.json of %s: %w", name, err)
	}
	switch bin := pkg.Bin.(type) {
	case string: // one command, named after the package
		bins = []string{path.Base(name)}
	case map[string]any:
		for b := range bin {
			bins = append(bins, b)
		}
		slices.Sort(bins)
	}
	return pkg.Version, bins, nil
}
