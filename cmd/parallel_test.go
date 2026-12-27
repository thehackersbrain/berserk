package cmd

// Installs and updates with `parallel: true`, the shipped catalog's setting.
// Under `go test -race` the berserk they run has the race detector as well.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// parallelSystem has a catalog with four tools of every backend.
func parallelSystem(t *testing.T) (s *fakeOS, cfg string, tools []string) {
	t.Helper()
	s = newFakeOS(t)
	var b strings.Builder
	b.WriteString("tools:\n")
	for i := range 4 {
		for installer, entry := range map[string]string{
			"pipx":   "repo: o/%s",
			"cargo":  "package: %s",
			"go":     "repo: o/%s",
			"gem":    "package: %s",
			"npm":    "package: \"%s@latest\"",
			"binary": "repo: o/%s",
			"git":    "repo: o/%s",
			"system": "arch_package: %s",
			"custom": "steps: ['echo +custom >> $FAKE/running', 'sleep 0.05', 'echo %s -custom | cut -d\" \" -f2 >> $FAKE/running']",
		} {
			name := fmt.Sprintf("%s%d", installer, i)
			fmt.Fprintf(&b, "  - {name: %s, installer: %s, %s, depends: {arch: [lib%d]}}\n", name, installer, fmt.Sprintf(entry, name), i)
			tools = append(tools, name)
			s.set("repo-packages", name)
			github.release("o/"+name, asset{name, program("1.0.0")})
		}
		s.set("repo-packages", fmt.Sprintf("lib%d", i))
	}
	return s, catalog(t, map[string]*string{
		"packages/tools.yaml": ptr(b.String()),
		"config.yaml":         ptr("parallel: true\ninstall_dir: " + s.path("usr/bin") + "\n"),
	}), tools
}

func TestParallelInstallAndUpdate(t *testing.T) {
	s, cfg, tools := parallelSystem(t)

	r := s.run(cfg, "install", "-y", "--all")
	wantCode(t, r, 0)
	for _, name := range tools {
		if !s.recorded(name) {
			t.Errorf("%s isn't recorded", name)
		}
		if n := strings.Count(r.stdout, " "+name+" installed"); n != 1 {
			t.Errorf("%q printed %d times", name+" installed", n)
		}
	}

	r = s.run(cfg, append([]string{"update", "-y"}, tools...)...)
	wantCode(t, r, 0)
	for _, name := range tools {
		if n := strings.Count(r.stdout, " "+name+" updated"); n != 1 {
			t.Errorf("%q printed %d times", name+" updated", n)
		}
	}
	if t.Failed() {
		t.Logf("--- stdout ---\n%s\n--- stderr ---\n%s", r.stdout, r.stderr)
	}
}

func TestParallelFailuresAreCounted(t *testing.T) {
	s, cfg, tools := parallelSystem(t)
	s.set("fail", "pipx install*", "cargo install cargo*")
	r := s.run(cfg, "install", "-y", "--all")
	wantCode(t, r, 1)
	mustContain(t, r, "8 tool(s) failed to install")
	for _, name := range tools {
		broken := strings.HasPrefix(name, "pipx") || strings.HasPrefix(name, "cargo")
		if s.recorded(name) == broken {
			t.Errorf("%s: recorded %v", name, !broken)
		}
	}
}

func TestParallelBackendSweep(t *testing.T) {
	s, cfg, _ := parallelSystem(t)
	wantCode(t, s.sh("cargo install cargo-update"), 0)
	wantCode(t, s.run(cfg, "install", "-y", "--all"), 0)
	r := s.run(cfg, "update", "--tools")
	wantCode(t, r, 0)
	mustContain(t, r, "All backends updated")
}

// atOnce returns the most jobs that ran at the same time, by kind, and "" for
// all together.
func (s *fakeOS) atOnce() map[string]int {
	now, most := map[string]int{}, map[string]int{}
	for _, l := range strings.Fields(s.read("running")) {
		for _, kind := range []string{"", l[1:]} {
			if l[0] == '+' {
				now[kind]++
			} else {
				now[kind]--
			}
			most[kind] = max(most[kind], now[kind])
		}
	}
	return most
}

func TestOnlyAFewAtOnce(t *testing.T) {
	s, cfg, tools := parallelSystem(t)
	wantCode(t, s.sh("cargo install cargo-update"), 0)
	// Without dependencies, which would make them wait for pacman in turn.
	file := filepath.Join(cfg, "packages/tools.yaml")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, regexp.MustCompile(`, depends: [^\n]*`).ReplaceAll(b, []byte("}")), 0o644); err != nil {
		t.Fatal(err)
	}
	s.set("slow")
	for _, args := range [][]string{
		{"install", "-y", "--all"},
		append([]string{"update", "-y"}, tools...),
		{"update", "--tools"},
	} {
		s.clear("running")
		wantCode(t, s.run(cfg, args...), 0)
		most := s.atOnce()
		if most[""] > 4 || most[""] < 2 {
			t.Errorf("%s: up to %d at once", args[:2], most[""])
		}
		// custom scripts share the terminal; npm and gem have one folder each.
		for _, kind := range []string{"custom", "npm", "gem"} {
			if most[kind] > 1 {
				t.Errorf("%s: %d %s at once", args[:2], most[kind], kind)
			}
		}
	}
}

func TestToolsNamedTwice(t *testing.T) {
	cfg := catalog(t, map[string]*string{"packages/tools.yaml": ptr("tools:\n  - {name: netexec, aliases: [nxc], installer: cargo}\n")})
	s := newFakeOS(t)
	s.set("repo-packages", "nmap")
	once := func(cmd, done string, args ...string) {
		t.Helper()
		s.clear("log")
		r := s.run(cfg, args...)
		wantCode(t, r, 0)
		s.wantChanges(strings.Split(cmd, "\n")...)
		if n := strings.Count(r.stdout, done); n != 1 {
			t.Errorf("%q printed %d times", done, n)
		}
	}
	once("cargo install netexec", "netexec installed", "install", "netexec", "nxc", "netexec")
	once("cargo install --force netexec", "netexec updated", "update", "nxc", "netexec")
	once("cargo uninstall netexec", "netexec removed", "remove", "netexec", "nxc")
	once("pacman -Spdd --print-format %n -- nmap\nsudo pacman -S --needed --noconfirm nmap", "nmap installed", "install", "-y", "nmap", "nmap")
	once("sudo pacman -Rns --noconfirm nmap", "nmap removed", "remove", "-y", "nmap", "nmap")
}
