package cmd

// Installs and updates with `parallel: true`, the shipped catalog's setting.
// Under `go test -race` the berserk they run has the race detector as well.

import (
	"fmt"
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
			"custom": "steps: [\"echo %s\"]",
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
