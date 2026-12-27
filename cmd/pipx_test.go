package cmd

import (
	"strings"
	"testing"
)

// venvFile reads a file from the venv the fake pipx made.
func venvFile(s *fakeOS, pkg, file string) string {
	return s.read("home/.local/share/pipx/venvs/" + pkg + "/" + file)
}

func onPython(t *testing.T, s *fakeOS, pkg, version string) {
	t.Helper()
	if m := venvFile(s, pkg, "pipx_metadata.json"); !strings.Contains(m, `"Python `+version+`.`) {
		t.Errorf("%s isn't on Python %s: %s", pkg, version, m)
	}
}

// An entry can ask for another Python than Arch's, which pipx downloads, and
// for packages upstream forgot to depend on.
func TestPipxPythonAndPipDeps(t *testing.T) {
	const (
		before = `tools:
  - {name: cloud, installer: pipx, package: cloud}
  - {name: shell, installer: pipx, repo: o/shell}
  - {name: other, installer: pipx, package: other}
`
		after = `tools:
  - {name: cloud, installer: pipx, package: cloud, python_version: "3.13"}
  - {name: shell, installer: pipx, repo: o/shell, python_version: "3.11", pip_deps: ["setuptools<81", six]}
  - {name: other, installer: pipx, package: other}
`
		python = " --fetch-python=missing"
		cloud  = "cloud --python python3.13" + python
		shell  = "git+https://github.com/o/shell --python python3.11" + python + " --preinstall setuptools<81 --preinstall six"
	)
	system := func(t *testing.T) (s *fakeOS, cfg string) {
		s = newFakeOS(t)
		old := catalog(t, map[string]*string{"packages/tools.yaml": ptr(before)})
		wantCode(t, s.run(old, "install", "--all"), 0)
		wantCode(t, s.sh("cargo install cargo-update"), 0)
		s.clear("log")
		return s, catalog(t, map[string]*string{"packages/tools.yaml": ptr(after)})
	}
	forced := func(s *fakeOS) (n int) { return strings.Count(s.read("log"), "pipx install --force") }

	t.Run("install", func(t *testing.T) {
		s := newFakeOS(t)
		cfg := catalog(t, map[string]*string{"packages/tools.yaml": ptr(after)})
		wantCode(t, s.run(cfg, "install", "shell"), 0)
		s.wantChanges("pipx install " + shell)
		onPython(t, s, "shell", "3.11")
		if got := venvFile(s, "shell", "preinstalled"); got != "setuptools<81\nsix" && got != "setuptools<81\nsix\n" {
			t.Errorf("preinstalled %q", got)
		}
	})
	for _, args := range [][]string{{"install", "cloud"}, {"update", "cloud"}} {
		t.Run(args[0]+" over another Python", func(t *testing.T) {
			s, cfg := system(t)
			wantCode(t, s.run(cfg, args...), 0)
			onPython(t, s, "cloud", "3.13")
			mustContain(t, s.sh("cloud"), "cloud 1.0.0 from pipx")
		})
	}
	t.Run("full update", func(t *testing.T) {
		s, cfg := system(t)
		r := s.run(cfg, "update", "--tools", "--dry-run")
		wantCode(t, r, 0)
		mustContain(t, r, "would update cloud: Python 3.14.7 -> Python 3.13", "would update shell: Python 3.14.7 -> Python 3.11")
		mustNotContain(t, r, "would update other")
		onPython(t, s, "cloud", "3.14")

		wantCode(t, s.run(cfg, "update", "--tools"), 0)
		onPython(t, s, "cloud", "3.13")
		onPython(t, s, "shell", "3.11")
		onPython(t, s, "other", "3.14")
		if n := forced(s); n != 2 {
			t.Errorf("%d tools installed again, not 2:\n%s", n, s.read("log"))
		}
		if log := s.read("log"); !strings.Contains(log, "pipx install --force "+cloud) {
			t.Errorf("log:\n%s", log)
		}

		// Once is enough, and a new version keeps the Python.
		s.clear("log")
		s.set("latest", "cloud 2.0.0")
		wantCode(t, s.run(cfg, "update", "--tools"), 0)
		onPython(t, s, "cloud", "3.13")
		if n := forced(s); n != 0 || s.entry("cloud").Version != "2.0.0" {
			t.Errorf("%d installed again; recorded %+v", n, s.entry("cloud"))
		}
	})
	t.Run("a failed switch keeps the old one", func(t *testing.T) {
		s, cfg := system(t)
		s.set("fail", "pipx install --force*")
		wantCode(t, s.run(cfg, "update", "cloud"), 1)
		onPython(t, s, "cloud", "3.14")
		mustContain(t, s.sh("cloud"), "cloud 1.0.0 from pipx")
		s.clear("fail")
		wantCode(t, s.run(cfg, "update", "cloud"), 0)
		onPython(t, s, "cloud", "3.13")
		mustContain(t, s.sh("ls -A ~/.local/share/pipx"), "venvs")
		mustNotContain(t, s.sh("ls -A ~/.local/share/pipx ~/.local/share/pipx/venvs"), "berserk")
	})
	t.Run("not installed by berserk", func(t *testing.T) {
		s := newFakeOS(t)
		cfg := catalog(t, map[string]*string{"packages/tools.yaml": ptr(after)})
		wantCode(t, s.sh("pipx install cloud"), 0)
		wantCode(t, s.sh("cargo install cargo-update"), 0)
		wantCode(t, s.run(cfg, "update", "--tools"), 0)
		onPython(t, s, "cloud", "3.14")

		// The one by hand is from PyPI, the catalog's from git.
		wantCode(t, s.sh("pipx install shell"), 0)
		wantCode(t, s.run(cfg, "install", "shell"), 0)
		onPython(t, s, "shell", "3.11")
	})
}
