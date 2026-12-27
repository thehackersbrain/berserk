package cmd

// `install --source` compiles a tool that normally comes from a release.

import (
	"strings"
	"testing"
)

const probeURL = "https://github.com/o/probe"

// sourceWays are `source:` blocks, and what berserk runs for each to install
// and to update. %s is the commit.
var sourceWays = map[string]struct{ block, install, update string }{
	"go": {"{installer: go, package: github.com/o/probe@main}",
		"go install github.com/o/probe@%s", "go install github.com/o/probe@%s"},
	"cargo": {"{installer: cargo, repo: o/probe}",
		"cargo install --git " + probeURL + " --rev %s probe", "cargo install --force --git " + probeURL + " --rev %s probe"},
	"pipx": {"{installer: pipx, repo: o/probe}",
		"pipx install git+" + probeURL, "pipx install --force git+" + probeURL},
	"custom": {`{installer: custom, repo: o/probe, steps: ['mkdir -p ~/.local/bin; printf "#!/bin/sh\necho probe from custom\n" > ~/.local/bin/probe; chmod +x ~/.local/bin/probe'], remove_steps: ['rm ~/.local/bin/probe']}`,
		"", ""},
}

// newCommit makes upstream's version, and so its last commit, a new one.
func (s *fakeOS) newCommit(version string) {
	s.set("latest", probeURL+" "+version, "git+"+probeURL+" "+version, "github.com/o/probe "+version)
}

func TestInstallFromSource(t *testing.T) {
	for kind, way := range sourceWays {
		for _, sweep := range []bool{false, true} {
			name, update := kind, []string{"update", "probe"}
			if sweep {
				name, update = kind+" with the full update", []string{"update", "--tools"}
			}
			t.Run(name, func(t *testing.T) {
				s := probeSystem(t)
				cfg := probeCatalog(t, s, probeEntries["binary"]+", source: "+way.block)
				changed := func(want, version string) {
					t.Helper()
					var got []string
					for _, l := range s.changes() {
						if strings.Contains(l, "probe") && !strings.HasPrefix(l, "pipx upgrade-all") {
							got = append(got, l)
						}
					}
					if want == "" && len(got) == 0 {
						return
					}
					if want = strings.ReplaceAll(want, "%s", commit(version)); len(got) != 1 || got[0] != want {
						t.Errorf("ran %q, want %q", got, want)
					}
				}

				s.clear("log")
				wantCode(t, s.run(cfg, "install", "--source", "probe"), 0)
				changed(way.install, "1.0.0")
				e := s.entry("probe")
				if e.Installer != kind || !e.Source || e.Commit != commit("1.0.0") {
					t.Errorf("recorded %+v", e)
				}

				// Nothing new, also when there's a new release.
				github.release("o/probe", asset{"probe", "#!/bin/sh\necho probe from binary\n"})
				github.tag("o/probe", "v9")
				s.clear("log")
				wantCode(t, s.run(cfg, update...), 0)
				changed("", "")

				s.newCommit("1.1.0")
				s.clear("log")
				wantCode(t, s.run(cfg, update...), 0)
				changed(way.update, "1.1.0")
				if e := s.entry("probe"); e.Commit != commit("1.1.0") || !e.Source {
					t.Errorf("recorded %+v", e)
				}

				// A deleted command counts as something to do.
				s.clear(strings.TrimPrefix(s.copies()[0], s.path("")+"/"))
				wantCode(t, s.run(cfg, update...), 0)
				mustContain(t, s.sh(s.copies()[0]), "from "+kind)

				// And back to the release.
				wantCode(t, s.run(cfg, "install", "probe"), 0)
				if c := s.copies(); len(c) != 1 || s.entry("probe").Source {
					t.Errorf("left %q", c)
				}
				mustContain(t, s.sh("probe"), "from binary")

				wantCode(t, s.run(cfg, "install", "--source", "probe"), 0)
				wantCode(t, s.run(cfg, "remove", "probe"), 0)
				if c := s.copies(); len(c) != 0 {
					t.Errorf("left %q", c)
				}
			})
		}
	}
}

func TestSourceWithTheSameInstaller(t *testing.T) {
	s := probeSystem(t)
	cfg := probeCatalog(t, s, "installer: cargo, source: {installer: cargo, repo: o/probe}")
	for _, args := range [][]string{{"install", "probe"}, {"install", "--source", "probe"}, {"install", "probe"}} {
		s.clear("log")
		wantCode(t, s.run(cfg, args...), 0)
		if len(args) == 3 != s.entry("probe").Source {
			t.Errorf("%v: recorded %+v", args, s.entry("probe"))
		}
		// Uninstalling the old copy would take the new one along.
		if c := s.copies(); len(c) != 1 || strings.Contains(s.read("log"), "uninstall") {
			t.Errorf("%v: found %q", args, c)
		}
	}
}

func TestSourceCrateAndTheFullUpdate(t *testing.T) {
	const crate = "installer: cargo"
	const both = crate + ", source: {installer: cargo, repo: o/probe}"
	s := probeSystem(t)
	wantCode(t, s.sh("cargo uninstall cargo-update"), 0)
	wantCode(t, s.run(probeCatalog(t, s, both), "install", "--source", "probe"), 0)

	// Without cargo-update, berserk updates crates by name. That would bring
	// back the one from crates.io.
	s.clear("log")
	wantCode(t, s.run(probeCatalog(t, s, both), "update", "--tools"), 0)
	if log := s.read("log"); strings.Contains(log, "cargo install probe") {
		t.Errorf("ran:\n%s", log)
	}

	// Unless the entry has no source any more.
	wantCode(t, s.run(probeCatalog(t, s, crate), "update", "--tools"), 0)
	if log := s.read("log"); !strings.Contains(log, "cargo install --force probe") || s.entry("probe").Source {
		t.Errorf("ran:\n%s\nstate:\n%s", log, s.state())
	}
}

func TestSourceHasItsOwnRemoveSteps(t *testing.T) {
	s := probeSystem(t)
	cfg := probeCatalog(t, s, probeEntries["custom"]+", source: {installer: custom, repo: o/probe, "+
		`steps: ['mkdir -p ~/go/bin', 'cp /bin/true ~/go/bin/probe'], remove_steps: ['rm ~/go/bin/probe']}`)
	wantCode(t, s.run(cfg, "install", "probe"), 0)
	wantCode(t, s.run(cfg, "install", "--source", "probe"), 0)
	if c := s.copies(); len(c) != 1 || !strings.Contains(c[0], "go/bin") {
		t.Errorf("found %q", c)
	}
	wantCode(t, s.run(cfg, "remove", "probe"), 0)
	if c := s.copies(); len(c) != 0 {
		t.Errorf("left %q", c)
	}
}

func TestReleaseRemoveStepsWhenSwitching(t *testing.T) {
	s := probeSystem(t)
	cfg := probeCatalog(t, s, probeEntries["custom"]+", source: {installer: pipx, repo: o/probe, remove_steps: ['exit 1']}")
	wantCode(t, s.run(cfg, "install", "probe"), 0)
	wantCode(t, s.run(cfg, "install", "--source", "probe"), 0) // removes the release with its own steps
	mustContain(t, s.sh("probe"), "from pipx")
}

func TestSourceProblems(t *testing.T) {
	const tools = `tools:
  - {name: rel, installer: binary, repo: o/scanner, profiles: [p]}
  - {name: both, installer: binary, repo: o/probe, asset_pattern: probe, bins: [probe], profiles: [p], source: {installer: go, repo: o/probe}}
  - {name: builds, installer: go, repo: o/builds, profiles: [p]}
  - {name: py, installer: pipx, repo: o/py}
  - {name: pypi, installer: pipx, package: pypi}
`
	setup := func(t *testing.T) (*fakeOS, string) {
		s := probeSystem(t)
		github.release("o/scanner", asset{"rel", program("1")})
		return s, catalog(t, map[string]*string{
			"packages/tools.yaml": ptr(tools),
			"profiles.yaml":       ptr("profiles:\n  - name: p\n"),
			"config.yaml":         ptr("install_dir: " + s.path("usr/bin") + "\n"),
		})
	}
	t.Run("a release without a source", func(t *testing.T) {
		s, cfg := setup(t)
		s.clear("log")
		for _, name := range []string{"rel", "pypi", "nosuch"} {
			r := s.run(cfg, "install", "--source", "both", name)
			wantCode(t, r, 1)
			mustContain(t, r, name)
			mustNotContain(t, r, "Usage")
		}
		s.wantChanges()
	})
	t.Run("always compiled", func(t *testing.T) {
		s, cfg := setup(t)
		r := s.run(cfg, "install", "--source", "builds", "py")
		wantCode(t, r, 0)
		mustContain(t, r, "builds, py", "anyway")
		if s.entry("builds").Source {
			t.Error("recorded as a choice")
		}
	})
	t.Run("a profile", func(t *testing.T) {
		s, cfg := setup(t)
		r := s.run(cfg, "install", "--source", "--profile", "p")
		wantCode(t, r, 0)
		mustContain(t, r, "releases", "rel")
		if s.entry("rel").Installer != "binary" || !s.entry("both").Source || s.entry("builds").Installer != "go" {
			t.Errorf("state:\n%s", s.state())
		}
	})
	t.Run("the entry dropped its source", func(t *testing.T) {
		s, cfg := setup(t)
		wantCode(t, s.run(cfg, "install", "--source", "both"), 0)
		without := strings.Replace(tools, ", source: {installer: go, repo: o/probe}", "", 1)
		cfg = catalog(t, map[string]*string{"packages/tools.yaml": ptr(without), "profiles.yaml": ptr("profiles:\n  - name: p\n"), "config.yaml": ptr("install_dir: " + s.path("usr/local/bin") + "\n")})
		wantCode(t, s.run(cfg, "update", "--tools"), 0)
		if c := s.copies(); len(c) != 1 || s.entry("both").Installer != "binary" || s.entry("both").Source {
			t.Errorf("found %q; state:\n%s", c, s.state())
		}
	})
	t.Run("upstream can't be reached", func(t *testing.T) {
		s, cfg := setup(t)
		s.set("fail", "git ls-remote*")
		wantCode(t, s.run(cfg, "install", "--source", "both"), 1)
		if s.state() != "" && s.entry("both").Installer != "" {
			t.Error("recorded")
		}
	})
	t.Run("a dry run", func(t *testing.T) {
		s, cfg := setup(t)
		s.clear("log")
		mustContain(t, s.run(cfg, "install", "--source", "--dry-run", "both"), "would install both via go, from source")
		s.wantChanges()
		wantCode(t, s.run(cfg, "install", "--source", "both"), 0)
		mustContain(t, s.run(cfg, "install", "--dry-run", "both"), "would move both from go, from source to binary")
		mustNotContain(t, s.run(cfg, "update", "--tools", "--dry-run"), "both")
	})
	t.Run("info", func(t *testing.T) {
		s, cfg := setup(t)
		mustContain(t, s.run(cfg, "search", "info", "both"), "with --source (go)")
		mustContain(t, s.run(cfg, "search", "info", "builds"), "always")
		mustContain(t, s.run(cfg, "search", "info", "rel"), "From source", "no")
	})
	t.Run("validation", func(t *testing.T) {
		for block, want := range map[string]string{
			"{repo: o/x}":                       "tool x: source: missing required field 'installer'",
			"{installer: binary, repo: o/x}":    "tool x: source: 'binary' doesn't compile",
			"{installer: go}":                   "tool x: source: go installer needs",
			"{installer: go, package: a.org/x}": "tool x: source: needs a 'repo'",
			"{installer: cargo}":                "tool x: source: needs a 'repo'",
			"{installer: custom, repo: o/x}":    "tool x: source: custom installer needs a non-empty 'steps'",
			"{installer: git, repo: o/x, source: {installer: go, repo: o/x}}": "tool x: source: can't have a 'source'",
		} {
			r := bk(t, catalog(t, map[string]*string{"packages/tools.yaml": ptr("tools:\n  - {name: x, installer: binary, repo: o/x, source: " + block + "}\n")}), "list")
			wantCode(t, r, 1)
			mustContain(t, r, want)
		}
	})
}
