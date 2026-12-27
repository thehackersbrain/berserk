package cmd

// Install, update and remove for every backend, on the fake system. These
// cover what works. What doesn't yet is listed under "Known failures" in
// PLANS.md, and gets its test together with its fix.

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// step is one berserk command: what it should run, and which command to break
// to see it fail.
type step struct {
	runs []string
	fail string // glob for the fake to fail; "" when berserk runs nothing here
}

type backendCase struct {
	tool    string // name in the catalog
	yaml    string // the rest of its entry
	command string // what it installs, as typed in a shell
	setup   func(t *testing.T, s *fakeOS)
	newer   func(t *testing.T, s *fakeOS) // upstream releases 2.0.0

	install, update step
	remove          *step // nil: broken today, see PLANS.md
}

const (
	venv, shims = "/venvs/scripts", "/bin"
	npmInstall  = "npm install -g --prefix ~/.local --dangerously-allow-all-scripts "
)

func backendCases() map[string]backendCase {
	latest := func(source string) func(*testing.T, *fakeOS) {
		return func(_ *testing.T, s *fakeOS) { s.set("latest", source+" 2.0.0") }
	}
	pip := func(args string) string { return "pip install " + args }
	reqs := "-r " + optDir + "/scripts/requirements.txt"

	return map[string]backendCase{
		"pipx from a repo": {
			tool: "webtool", yaml: "installer: pipx, repo: o/webtool", command: "webtool",
			newer:   latest("git+https://github.com/o/webtool"),
			install: step{[]string{"pipx install git+https://github.com/o/webtool"}, "pipx install*"},
			update:  step{[]string{"pipx install --force git+https://github.com/o/webtool"}, "pipx install*"},
			remove:  &step{[]string{"pipx uninstall webtool"}, "pipx uninstall*"},
		},
		"pipx from PyPI with a Python version": {
			tool: "oldtool", yaml: `installer: pipx, package: oldtool, python_version: "3.11"`, command: "oldtool",
			newer:   latest("oldtool"),
			install: step{[]string{"pipx install oldtool --python python3.11"}, "pipx install*"},
			update:  step{[]string{"pipx install --force oldtool --python python3.11"}, "pipx install*"},
			remove:  &step{[]string{"pipx uninstall oldtool"}, "pipx uninstall*"},
		},
		"cargo": {
			tool: "scan", yaml: "installer: cargo", command: "scan",
			newer:   latest("scan"),
			install: step{[]string{"cargo install scan"}, "cargo install scan"},
			update:  step{[]string{"cargo install --force scan"}, "cargo install --force*"},
			remove:  &step{[]string{"cargo uninstall scan"}, "cargo uninstall*"},
		},
		"go from a repo": {
			tool: "probe", yaml: "installer: go, repo: o/probe", command: "probe",
			newer:   latest("github.com/o/probe"),
			install: step{[]string{"go install github.com/o/probe@latest"}, "go install*"},
			update:  step{[]string{"go install github.com/o/probe@latest"}, "go install*"},
			remove:  &step{},
		},
		"go from a package path": {
			tool: "fuzz", yaml: "installer: go, package: github.com/o/fuzz/v2@v2.1.0", command: "fuzz",
			newer:   latest("github.com/o/fuzz/v2"),
			install: step{[]string{"go install github.com/o/fuzz/v2@v2.1.0"}, "go install*"},
			update:  step{[]string{"go install github.com/o/fuzz/v2@v2.1.0"}, "go install*"},
			remove:  &step{},
		},
		"gem with another package name": {
			tool: "wp", yaml: "installer: gem, package: wpscan",
			// Not on PATH until doctor adds it.
			command: "~/.local/share/gem/ruby/3.4.0/bin/wpscan",
			newer:   latest("wpscan"),
			install: step{[]string{"gem install --user-install wpscan"}, "gem install*"},
			update:  step{[]string{"gem update --user-install wpscan"}, "gem update*"},
			remove:  &step{[]string{"gem uninstall wpscan"}, "gem uninstall*"},
		},
		"npm": {
			tool: "ai", yaml: `installer: npm, package: "@o/ai-cli@latest"`, command: "ai-cli",
			newer:   latest("@o/ai-cli"),
			install: step{[]string{npmInstall + "@o/ai-cli@latest"}, "npm install*"},
			update:  step{[]string{npmInstall + "@o/ai-cli@latest"}, "npm install*"},
			// Without @latest, which npm refuses here.
			remove: &step{[]string{"npm uninstall -g --prefix ~/.local @o/ai-cli"}, "npm uninstall*"},
		},
		"binary": {
			tool: "scanner", yaml: "installer: binary, repo: o/scanner", command: "scanner",
			setup: func(t *testing.T, _ *fakeOS) {
				github.release("o/scanner", asset{"scanner.tar.gz", tarGz(t, "scanner", "#!/bin/sh\necho scanner 1.0.0\n")})
			},
			newer: func(t *testing.T, _ *fakeOS) {
				github.release("o/scanner", asset{"scanner.tar.gz", tarGz(t, "scanner", "#!/bin/sh\necho scanner 2.0.0\n")})
				github.tag("o/scanner", "v2.0.0")
			},
			remove: &step{},
		},
		"git with Python scripts": {
			tool: "scripts", yaml: "installer: git, repo: o/scripts, runtime: python, entry_scripts: [roast.py, dump.py], pip_deps: [impacket, ldap3]", command: "",
			setup: func(_ *testing.T, s *fakeOS) {
				s.set("upstream/scripts/roast.py", "v1")
				s.set("upstream/scripts/requirements.txt", "requests")
			},
			install: step{[]string{
				"git clone https://github.com/o/scripts " + optDir + "/scripts",
				"python3 -m venv " + optDir + venv,
				pip(reqs), pip("impacket ldap3"),
			}, "git clone*"},
			update: step{[]string{"git -C " + optDir + "/scripts pull --ff-only", pip(reqs), pip("impacket ldap3")}, "git -C*"},
			remove: &step{},
		},
		"system with another package name": {
			tool: "exif", yaml: "installer: system, arch_package: perl-image-exiftool", command: "exiftool",
			setup: func(_ *testing.T, s *fakeOS) {
				s.set("repo-packages", "perl-image-exiftool")
				s.set("provides", "perl-image-exiftool perl-image-exiftool exiftool")
			},
			newer:   latest("perl-image-exiftool"),
			install: step{[]string{"sudo pacman -S --needed --noconfirm perl-image-exiftool"}, "sudo pacman*"},
			update:  step{[]string{"sudo pacman -Syu --noconfirm perl-image-exiftool"}, "sudo pacman*"},
			remove:  &step{[]string{"sudo pacman -Rns --noconfirm perl-image-exiftool"}, "sudo pacman*"},
		},
		"custom": {
			tool: "own", yaml: "installer: custom, steps: ['pacman -Spdd own', 'mkdir -p ~/.local/bin && printf \"#!/bin/sh\\necho own $(cat $FAKE/own-version)\\n\" > ~/.local/bin/own && chmod +x ~/.local/bin/own']",
			command: "own",
			setup: func(_ *testing.T, s *fakeOS) {
				s.set("repo-packages", "own") // lets the first step pass, or fail
				s.set("own-version", "1.0.0")
			},
			newer:   func(_ *testing.T, s *fakeOS) { s.clear("own-version"); s.set("own-version", "2.0.0") },
			install: step{[]string{"pacman -Spdd own"}, "pacman*"},
			update:  step{[]string{"pacman -Spdd own"}, "pacman*"},
		},
	}
}

func (c backendCase) catalog(t *testing.T, s *fakeOS) string {
	t.Helper()
	return catalog(t, map[string]*string{
		"packages/tools.yaml": ptr("tools:\n  - {name: " + c.tool + ", " + c.yaml + "}\n"),
		"config.yaml":         ptr("parallel: false\ninstall_dir: " + s.path("usr/bin") + "\n"),
	})
}

func (c backendCase) begin(t *testing.T) (*fakeOS, string) {
	t.Helper()
	s := newFakeOS(t)
	if c.setup != nil {
		c.setup(t, s)
	}
	return s, c.catalog(t, s)
}

func (s *fakeOS) recorded(tool string) bool {
	s.t.Helper()
	return strings.Contains(s.state(), "\n    "+tool+":\n")
}

func TestBackendLifecycle(t *testing.T) {
	for name, c := range backendCases() {
		t.Run(name, func(t *testing.T) {
			s, cfg := c.begin(t)
			wantVersion := func(v string) {
				t.Helper()
				if c.command != "" {
					mustContain(t, s.sh(c.command), filepath.Base(c.command)+" "+v)
				}
			}

			r := s.run(cfg, "install", "-y", c.tool)
			wantCode(t, r, 0)
			mustContain(t, r, c.tool+" installed")
			s.wantChanges(c.install.runs...)
			wantVersion("1.0.0")
			if !s.recorded(c.tool) {
				t.Errorf("not recorded:\n%s", s.state())
			}

			if c.newer != nil {
				c.newer(t, s)
			}
			r = s.run(cfg, "update", "-y", c.tool)
			wantCode(t, r, 0)
			mustContain(t, r, c.tool+" updated")
			s.wantChanges(c.update.runs...)
			wantVersion("2.0.0")

			if c.remove == nil {
				return
			}
			r = s.run(cfg, "remove", "-y", c.tool)
			wantCode(t, r, 0)
			mustContain(t, r, c.tool+" removed")
			s.wantChanges(c.remove.runs...)
			if c.command != "" {
				wantCode(t, s.sh(c.command), 127)
			}
			if s.recorded(c.tool) {
				t.Errorf("still recorded:\n%s", s.state())
			}
		})
	}
}

func TestBackendFailures(t *testing.T) {
	for name, c := range backendCases() {
		for _, op := range []struct {
			name string
			step *step
			says string
		}{
			{"install", &c.install, "1 tool(s) failed to install"},
			{"update", &c.update, "1 update(s) failed"},
			{"remove", c.remove, "1 tool(s) failed to remove"},
		} {
			if op.step == nil || op.step.fail == "" {
				continue
			}
			t.Run(name+"/"+op.name, func(t *testing.T) {
				s, cfg := c.begin(t)
				if op.name != "install" {
					wantCode(t, s.run(cfg, "install", "-y", c.tool), 0)
				}
				s.set("fail", op.step.fail)
				r := s.run(cfg, op.name, "-y", c.tool)
				wantCode(t, r, 1)
				mustContain(t, r, op.says)
				mustNotContain(t, r, c.tool+" installed", c.tool+" updated", c.tool+" removed")
				// Only a failed install leaves nothing behind.
				if got := s.recorded(c.tool); got != (op.name != "install") {
					t.Errorf("recorded: %v\n%s", got, s.state())
				}
			})
		}
	}
}

// The backends where berserk does the work itself have no command to break.
func TestBackendFailuresWithoutACommand(t *testing.T) {
	cases := backendCases()

	t.Run("binary update", func(t *testing.T) {
		s, cfg := cases["binary"].begin(t)
		wantCode(t, s.run(cfg, "install", "scanner"), 0)
		github.answer("/repos/", http.StatusBadGateway)
		r := s.run(cfg, "update", "scanner")
		wantCode(t, r, 1)
		mustContain(t, r, "GitHub API returned 502", "1 update(s) failed")
		mustContain(t, s.sh("scanner"), "scanner 1.0.0") // the old one still works
	})
	for name, c := range map[string]backendCase{"binary remove": cases["binary"], "go remove": cases["go from a repo"]} {
		t.Run(name+" when it's already gone", func(t *testing.T) {
			s, cfg := c.begin(t)
			wantCode(t, s.run(cfg, "install", c.tool), 0)
			for _, dir := range []string{"usr/bin", "home/go/bin"} {
				s.clear(filepath.Join(dir, c.tool))
			}
			r := s.run(cfg, "remove", c.tool)
			wantCode(t, r, 1)
			mustContain(t, r, "failed to remove "+c.tool, "not found in")
		})
	}
	t.Run("go leaves a pacman copy alone", func(t *testing.T) {
		s, cfg := cases["go from a repo"].begin(t)
		s.set("repo-packages", "probe")
		wantCode(t, s.sh("sudo pacman -S probe"), 0)
		r := s.run(cfg, "remove", "probe")
		wantCode(t, r, 1)
		mustContain(t, r, "refusing to remove")
		wantCode(t, s.sh("probe"), 0)
	})
	t.Run("custom can't be removed", func(t *testing.T) {
		s, cfg := cases["custom"].begin(t)
		wantCode(t, s.run(cfg, "install", "own"), 0)
		r := s.run(cfg, "remove", "own")
		wantCode(t, r, 1)
		mustContain(t, r, "remove it manually")
		if !s.recorded("own") {
			t.Error("forgotten although it's still there")
		}
	})
}

// npm 12 skips install scripts nobody approved, only warns, and exits 0.
func TestNpmInstallScriptsRun(t *testing.T) {
	s, cfg := backendCases()["npm"].begin(t)
	s.set("npm-scripts", "@o/ai-cli")
	for _, args := range [][]string{{"install", "ai"}, {"update", "ai"}, {"update", "--backend", "npm"}} {
		r := s.run(cfg, args...)
		wantCode(t, r, 0)
		mustNotContain(t, r, "scripts blocked")
		if built := "home/.local/lib/node_modules/@o/ai-cli/built"; !s.exists(built) {
			t.Errorf("berserk %s: the install script didn't run", strings.Join(args, " "))
		}
	}
}

func TestGitPythonTool(t *testing.T) {
	s, cfg := backendCases()["git with Python scripts"].begin(t)
	wantCode(t, s.run(cfg, "install", "scripts"), 0)

	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(optDir + rel)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, name := range []string{"roast", "dump"} {
		want := "exec " + optDir + venv + "/bin/python " + optDir + "/scripts/" + name + `.py "$@"`
		if got := read(shims + "/" + name); !strings.Contains(got, want) {
			t.Errorf("%s runs:\n%s\nwant %s", name, got, want)
		}
	}

	s.clear("upstream/scripts/roast.py")
	s.set("upstream/scripts/roast.py", "v2")
	wantCode(t, s.run(cfg, "update", "scripts"), 0)
	if got := read("/scripts/roast.py"); got != "v2\n" {
		t.Errorf("after the update: %q", got)
	}

	wantCode(t, s.run(cfg, "remove", "scripts"), 0)
	for _, rel := range []string{"/scripts", venv, shims + "/roast", shims + "/dump"} {
		if _, err := os.Stat(optDir + rel); err == nil {
			t.Errorf("%s is still there", rel)
		}
	}
}

func TestDependenciesComeFirst(t *testing.T) {
	c := backendCase{tool: "webtool", yaml: "installer: pipx, repo: o/webtool, depends: {arch: [libpcap, jq]}"}
	const deps, tool = "sudo pacman -S --needed --noconfirm libpcap jq", "pipx install git+https://github.com/o/webtool"
	s, cfg := c.begin(t)

	r := s.run(cfg, "install", "-y", "webtool") // not in pacman's repos yet
	wantCode(t, r, 1)
	mustContain(t, r, "installing deps for webtool")
	s.wantChanges(deps)
	if s.recorded("webtool") {
		t.Error("recorded although a dependency failed")
	}

	s.set("repo-packages", "libpcap", "jq")
	wantCode(t, s.run(cfg, "install", "-y", "webtool"), 0)
	s.wantChanges(deps, tool)
}

func TestPacmanFallback(t *testing.T) {
	s := newFakeOS(t)
	s.set("repo-packages", "htop")
	cfg := catalog(t, nil)

	r := s.run(cfg, "install", "-y", "htop")
	wantCode(t, r, 0)
	mustContain(t, r, "isn't in the berserk catalog", "htop installed")
	s.wantChanges("pacman -Spdd --print-format %n -- htop", "sudo pacman -S --needed --noconfirm htop")
	if s.recorded("htop") {
		t.Error("recorded, but berserk doesn't own fallback packages")
	}

	wantCode(t, s.run(cfg, "remove", "-y", "htop"), 0)
	s.wantChanges("sudo pacman -Rns --noconfirm htop")

	r = s.run(cfg, "install", "--no-aur", "nowhere", "htop")
	wantCode(t, r, 1)
	mustContain(t, r, "not in the berserk catalog or pacman's repos: nowhere")
	s.wantChanges("pacman -Spdd --print-format %n -- nowhere", "pacman -Spdd --print-format %n -- htop")
}

func TestOneFailureDoesntStopTheOthers(t *testing.T) {
	s := newFakeOS(t)
	s.set("fail", "pipx install*recontool")
	r := s.run(catalog(t, nil), "install", "recontool", "webtool")
	wantCode(t, r, 1)
	mustContain(t, r, "1 tool(s) failed to install", "webtool installed")
	if s.recorded("recontool") || !s.recorded("webtool") {
		t.Errorf("state:\n%s", s.state())
	}
}

// --- the update without arguments -------------------------------------------

const sweepTools = `tools:
  - {name: webtool, installer: pipx, repo: o/webtool}
  - {name: scan, installer: cargo}
  - {name: probe, installer: go, repo: o/probe}
  - {name: other, installer: go, repo: o/other}
  - {name: wp, installer: gem, package: wpscan}
  - {name: scripts, installer: git, repo: o/scripts}
  - {name: ai, installer: npm, package: "@o/ai-cli@latest"}
  - {name: ai2, installer: npm}
`

// sweepSystem has every sweepTools tool except "other" and "ai2" installed.
func sweepSystem(t *testing.T) (*fakeOS, string) {
	t.Helper()
	s := newFakeOS(t)
	cfg := catalog(t, map[string]*string{"packages/tools.yaml": ptr(sweepTools)})
	wantCode(t, s.sh("cargo install cargo-update"), 0)
	wantCode(t, s.run(cfg, "install", "webtool", "scan", "probe", "wp", "scripts", "ai"), 0)
	s.clear("log")
	return s, cfg
}

func TestUpdateBackends(t *testing.T) {
	for backend, want := range map[string]string{
		"pipx":  "pipx upgrade-all",
		"cargo": "cargo install-update -a",
		"npm":   npmInstall + "@o/ai-cli@latest",
		"go":    "go install github.com/o/probe@latest",
		"gem":   "gem update --user-install wpscan",
		"git":   "git -C " + optDir + "/scripts pull --ff-only",
	} {
		t.Run(backend, func(t *testing.T) {
			s, cfg := sweepSystem(t)
			wantCode(t, s.run(cfg, "update", "--backend", backend), 0)
			s.wantChanges(want)

			s.set("fail", strings.ReplaceAll(want, "~", s.home))
			r := s.run(cfg, "update", "--backend", backend)
			wantCode(t, r, 1)
			mustContain(t, r, "1 update(s) failed")
			mustNotContain(t, r, "All backends updated")
		})
	}
}

func TestFullUpdate(t *testing.T) {
	t.Run("system, AUR, then tools", func(t *testing.T) {
		s, cfg := sweepSystem(t)
		wantCode(t, s.run(cfg, "update", "-y"), 0)
		got := s.changes()
		if len(got) < 4 || got[0] != "sudo pacman -Syu --noconfirm" || got[1] != "paru --version" || got[2] != "paru -Qua" {
			t.Errorf("commands run: %q", got)
		}
	})
	t.Run("a failed system update stops it", func(t *testing.T) {
		s, cfg := sweepSystem(t)
		s.set("fail", "sudo pacman*")
		wantCode(t, s.run(cfg, "update", "-y"), 1)
		s.wantChanges("sudo pacman -Syu --noconfirm")
	})
	t.Run("--no-aur", func(t *testing.T) {
		s, cfg := sweepSystem(t)
		wantCode(t, s.run(cfg, "update", "-y", "--no-aur"), 0)
		if got := strings.Join(s.changes(), "\n"); strings.Contains(got, "paru") {
			t.Errorf("the AUR was used:\n%s", got)
		}
	})
	t.Run("--tools leaves the system alone", func(t *testing.T) {
		s, cfg := sweepSystem(t)
		wantCode(t, s.run(cfg, "update", "-y", "--tools"), 0)
		if got := strings.Join(s.changes(), "\n"); strings.Contains(got, "pacman") || strings.Contains(got, "paru") || !strings.Contains(got, "pipx upgrade-all") {
			t.Errorf("commands run:\n%s", got)
		}
	})
	t.Run("--dry-run runs nothing", func(t *testing.T) {
		s, cfg := sweepSystem(t)
		r := s.run(cfg, "update", "--dry-run")
		wantCode(t, r, 0)
		mustContain(t, r, "would run: sudo pacman -Syu", "would run: pipx upgrade-all", "would update go tool: probe", "would update npm tool: ai\n")
		mustNotContain(t, r, "other") // not installed
		s.wantChanges()
	})
}
