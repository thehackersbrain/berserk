package cmd

// The state records what was really installed, so that update and remove still
// know after the catalog entry has changed.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/thehackersbrain/berserk/internal/state"
	"gopkg.in/yaml.v3"
)

func (s *fakeOS) entry(tool string) state.Entry {
	s.t.Helper()
	var f struct{ Tools map[string]state.Entry }
	if err := yaml.Unmarshal([]byte(s.state()), &f); err != nil {
		s.t.Fatal(err)
	}
	return f.Tools[tool]
}

// forgetDetails makes the state what berserk 0.6 and older wrote.
func (s *fakeOS) forgetDetails() {
	s.t.Helper()
	var f struct {
		Tools map[string]struct{ Installer string }
	}
	if err := yaml.Unmarshal([]byte(s.state()), &f); err != nil {
		s.t.Fatal(err)
	}
	old, err := yaml.Marshal(f)
	if err != nil {
		s.t.Fatal(err)
	}
	s.clear("home/state/berserk/installed.yaml")
	s.set("home/state/berserk/installed.yaml", string(old))
}

func commit(version string) string {
	return fmt.Sprintf("%040s", strings.ReplaceAll(version, ".", ""))
}

func TestStateRecordsWhatWasInstalled(t *testing.T) {
	const gems = "~/.local/share/gem/ruby/3.4.0/bin/"
	want := map[string]struct {
		pkg, bins string
		version   string // before the number
		commit    bool
	}{ // per case in backendCases
		"pipx from a repo":                     {"webtool", "~/.local/bin/webtool", "", true},
		"pipx from PyPI with a Python version": {"oldtool", "~/.local/bin/oldtool", "", false},
		"cargo":                                {"scan", "~/.cargo/bin/scan", "", false},
		"go from a repo":                       {"github.com/o/probe", "~/go/bin/probe", "v", false},
		"go from a package path":               {"github.com/o/fuzz/v2", "~/go/bin/fuzz", "v", false},
		"gem with another package name":        {"wpscan", gems + "wpscan", "", false},
		"npm":                                  {"@o/ai-cli", "~/.local/bin/ai-cli", "", false},
		"binary":                               {"o/scanner", "INSTALL_DIR/scanner", "v", false},
		"git with Python scripts":              {"o/scripts", optDir + "/bin/roast " + optDir + "/bin/dump", "-", true},
		"system with another package name":     {"perl-image-exiftool", "", "-", false},
		"custom":                               {"", "~/.local/bin/own", "-", false},
	}
	for name, c := range backendCases() {
		t.Run(name, func(t *testing.T) {
			w, ok := want[name]
			if !ok {
				t.Fatal("no expected entry for this backend")
			}
			if c.tool == "own" {
				c.yaml += ", bins: [own]"
			}
			s, cfg := c.begin(t)
			check := func(version string) {
				t.Helper()
				e := s.entry(c.tool)
				bins := strings.ReplaceAll(strings.Join(e.Bins, " "), s.home+"/", "~/")
				bins = strings.ReplaceAll(bins, s.path("usr/bin")+"/", "INSTALL_DIR/")
				wantVersion := w.version + version
				if w.version == "-" {
					wantVersion = ""
				}
				wantCommit := ""
				if w.commit {
					wantCommit = commit(version)
				}
				if e.Package != w.pkg || bins != w.bins || e.Version != wantVersion || e.Commit != wantCommit || e.Updated.IsZero() {
					t.Errorf("recorded %+v\nwant package %q, bins %q, version %q, commit %q", e, w.pkg, w.bins, wantVersion, wantCommit)
				}
			}
			wantCode(t, s.run(cfg, "install", "-y", c.tool), 0)
			check("1.0.0")
			if c.newer != nil {
				c.newer(t, s)
			}
			if c.tool == "scripts" {
				s.set("latest", "https://github.com/o/scripts 2.0.0")
			}
			wantCode(t, s.run(cfg, "update", "-y", c.tool), 0)
			check("2.0.0")
		})
	}
}

func TestFullUpdateRefreshesTheState(t *testing.T) {
	s, cfg := sweepSystem(t)
	s.set("latest", "git+https://github.com/o/webtool 2.0.0", "scan 2.0.0", "github.com/o/probe 2.0.0",
		"wpscan 2.0.0", "@o/ai-cli 2.0.0", "https://github.com/o/scripts 2.0.0")
	wantCode(t, s.run(cfg, "update", "--tools"), 0)
	for tool, version := range map[string]string{"webtool": "2.0.0", "scan": "2.0.0", "probe": "v2.0.0", "wp": "2.0.0", "ai": "2.0.0"} {
		if got := s.entry(tool).Version; got != version {
			t.Errorf("%s: recorded version %q, want %q", tool, got, version)
		}
	}
	for _, tool := range []string{"webtool", "scripts"} {
		if got := s.entry(tool).Commit; got != commit("2.0.0") {
			t.Errorf("%s: recorded commit %q", tool, got)
		}
	}
	if s.recorded("other") || s.recorded("ai2") {
		t.Errorf("recorded a tool that isn't installed:\n%s", s.state())
	}
}

// berserk 0.6 and older recorded only the installer. The next update installs
// those tools again, once, and fills in the rest.
func TestUpdateFillsInOldState(t *testing.T) {
	all := []string{"webtool", "scan", "probe", "wp", "scripts", "ai"}
	reinstalls := []string{
		"pipx install --force git+https://github.com/o/webtool", "cargo install --force scan",
		"go install github.com/o/probe@latest", "gem update --user-install wpscan",
		"git -C " + optDir + "/scripts pull --ff-only", npmInstall + "@o/ai-cli@latest",
	}
	count := func(s *fakeOS, cmd string) (n int) {
		for _, c := range s.changes() {
			if c == cmd {
				n++
			}
		}
		return n
	}

	t.Run("once", func(t *testing.T) {
		s, cfg := sweepSystem(t)
		s.forgetDetails()
		r := s.run(cfg, "update", "--tools")
		wantCode(t, r, 0)
		mustContain(t, r, "once")
		for _, tool := range all {
			if s.entry(tool).Updated.IsZero() {
				t.Errorf("%s wasn't filled in:\n%s", tool, s.state())
			}
		}
		for _, cmd := range reinstalls {
			if n := count(s, cmd); n != 1 {
				t.Errorf("ran %d times: %s", n, cmd)
			}
		}
		if s.recorded("other") {
			t.Error("recorded a tool that isn't installed")
		}

		s.clear("log")
		mustNotContain(t, s.run(cfg, "update", "--tools"), "once")
		if count(s, reinstalls[0]) != 0 {
			t.Error("reinstalled again")
		}
	})
	t.Run("only the chosen backend", func(t *testing.T) {
		s, cfg := sweepSystem(t)
		s.forgetDetails()
		wantCode(t, s.run(cfg, "update", "--backend", "cargo"), 0)
		if s.entry("scan").Updated.IsZero() || !s.entry("webtool").Updated.IsZero() {
			t.Errorf("state:\n%s", s.state())
		}
	})
	t.Run("a failure is reported, and tried again", func(t *testing.T) {
		s, cfg := sweepSystem(t)
		s.forgetDetails()
		s.set("fail", "gem update*")
		r := s.run(cfg, "update", "--tools")
		wantCode(t, r, 1)
		mustContain(t, r, "1 update(s) failed")
		if !s.recorded("wp") || !s.entry("wp").Updated.IsZero() {
			t.Errorf("state:\n%s", s.state())
		}
		s.clear("fail")
		wantCode(t, s.run(cfg, "update", "--tools"), 0)
		if s.entry("wp").Updated.IsZero() {
			t.Error("not tried again")
		}
	})
	t.Run("binary and custom tools too", func(t *testing.T) {
		s := newFakeOS(t)
		github.release("o/scanner", asset{"scanner", program("scanner 1.0.0")})
		cfg := catalog(t, map[string]*string{
			"packages/tools.yaml": ptr("tools:\n  - {name: scanner, installer: binary, repo: o/scanner}\n  - {name: own, installer: custom, steps: ['touch ~/ran']}\n"),
			"config.yaml":         ptr("install_dir: " + s.path("usr/bin") + "\n"),
		})
		wantCode(t, s.run(cfg, "install", "scanner", "own"), 0)
		s.forgetDetails()
		s.clear("home/ran")
		wantCode(t, s.sh("cargo install cargo-update"), 0)
		wantCode(t, s.run(cfg, "update", "--tools"), 0)
		if s.entry("scanner").Version != "v1.0.0" || s.entry("own").Updated.IsZero() || !s.exists("home/ran") {
			t.Errorf("state:\n%s", s.state())
		}
	})
	t.Run("--dry-run", func(t *testing.T) {
		s, cfg := sweepSystem(t)
		s.forgetDetails()
		before := s.state()
		r := s.run(cfg, "update", "--tools", "--dry-run")
		wantCode(t, r, 0)
		mustContain(t, r, "once")
		s.wantChanges()
		if s.state() != before {
			t.Error("the state changed")
		}
	})
}

// `pipx install` does nothing when it has a package by that name, whatever it
// was installed from, and exits 0.
func TestPipxToolInstalledByHand(t *testing.T) {
	const cfgYAML = "tools:\n  - {name: webtool, installer: pipx, repo: o/webtool}\n"
	s := newFakeOS(t)
	cfg := catalog(t, map[string]*string{"packages/tools.yaml": ptr(cfgYAML)})
	wantCode(t, s.sh("pipx install webtool"), 0) // the one from PyPI
	s.clear("log")

	r := s.run(cfg, "install", "webtool")
	wantCode(t, r, 0)
	mustContain(t, r, "installed by hand", "webtool installed")
	const src = "git+https://github.com/o/webtool"
	s.wantChanges("pipx install "+src, "pipx install --force "+src)
	if e := s.entry("webtool"); e.Commit != commit("1.0.0") {
		t.Errorf("recorded %+v, not the one from the repo", e)
	}

	// berserk's own: installing it again gets the latest, like other backends.
	s.set("latest", src+" 2.0.0")
	r = s.run(cfg, "install", "webtool")
	wantCode(t, r, 0)
	mustNotContain(t, r, "by hand")
	if e := s.entry("webtool"); e.Version != "2.0.0" {
		t.Errorf("recorded %+v", e)
	}

	// If it can't be replaced, it isn't ours.
	s = newFakeOS(t)
	wantCode(t, s.sh("pipx install webtool"), 0)
	s.set("fail", "pipx install --force*")
	wantCode(t, s.run(cfg, "install", "webtool"), 1)
	if s.recorded("webtool") {
		t.Error("recorded a tool berserk didn't install")
	}
}
