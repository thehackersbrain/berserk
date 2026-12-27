package cmd

import (
	"fmt"
	"os"
	"testing"
)

func gone(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(optDir + p); err == nil {
			t.Errorf("%s is still there", p)
		}
	}
}

func TestGitInstallCanBeRetried(t *testing.T) {
	const venv, shims = "/venvs/scripts", "/bin"
	python := backendCases()["git with Python scripts"]

	for _, fail := range []string{"python3 -m venv*", "pip install -r*", "pip install impacket*"} {
		t.Run(fail, func(t *testing.T) {
			s, cfg := python.begin(t)
			s.set("fail", fail)
			wantCode(t, s.run(cfg, "install", "scripts"), 1)
			gone(t, "/scripts", venv, shims+"/roast")
			if s.recorded("scripts") {
				t.Error("recorded although it failed")
			}
			s.clear("fail")
			wantCode(t, s.run(cfg, "install", "scripts"), 0)
			wantCode(t, s.sh("test -x "+optDir+shims+"/roast"), 0)
		})
	}
	// berserk 0.6 and older left the clone, and refused to go on.
	t.Run("half done by an older berserk", func(t *testing.T) {
		s, cfg := python.begin(t)
		wantCode(t, s.sh("git clone https://github.com/o/scripts "+optDir+"/scripts"), 0)
		wantCode(t, s.run(cfg, "install", "scripts"), 0)
		if !s.recorded("scripts") {
			t.Error("not recorded")
		}
		if _, err := os.Stat(optDir + shims + "/roast"); err != nil {
			t.Error(err)
		}
	})
	t.Run("something else is in its place", func(t *testing.T) {
		for _, make := range []string{"git clone https://github.com/me/mine " + optDir + "/scripts", "mkdir " + optDir + "/scripts"} {
			s, cfg := python.begin(t)
			wantCode(t, s.sh(make), 0)
			s.clear("log")
			r := s.run(cfg, "install", "scripts")
			wantCode(t, r, 1)
			mustContain(t, r, optDir+"/scripts", "isn't a clone of https://github.com/o/scripts")
			s.wantChanges()
			if _, err := os.Stat(optDir + "/scripts"); err != nil {
				t.Error("deleted what isn't berserk's")
			}
		}
	})
	t.Run("installing it again updates it", func(t *testing.T) {
		s, cfg := python.begin(t)
		wantCode(t, s.run(cfg, "install", "scripts"), 0)
		s.set("latest", "https://github.com/o/scripts 2.0.0")
		wantCode(t, s.run(cfg, "install", "scripts"), 0)
		if c := s.entry("scripts").Commit; c != commit("2.0.0") {
			t.Errorf("recorded %s", c)
		}
	})
	t.Run("deleted by hand", func(t *testing.T) {
		for _, args := range [][]string{{"update", "scripts"}, {"update", "--backend", "git"}} {
			s, cfg := python.begin(t)
			wantCode(t, s.run(cfg, "install", "scripts"), 0)
			wantCode(t, s.sh(`rm -r "${FAKE_OPT:?}"/*`), 0)
			wantCode(t, s.run(cfg, args...), 0)
			wantCode(t, s.sh("test -x "+optDir+shims+"/roast"), 0)
		}
	})
}

// Only `berserk doctor` made /opt/berserk, so the first git tool failed.
func TestGitToolsMakeTheirFolder(t *testing.T) {
	s := newFakeOS(t)
	if err := os.Remove(optDir); err != nil {
		t.Fatal(err)
	}
	cfg := catalog(t, map[string]*string{"packages/tools.yaml": ptr(`tools:
  - {name: one, installer: git, repo: o/one}
  - {name: two, installer: git, repo: o/two}
`), "config.yaml": ptr("parallel: true\n")})
	wantCode(t, s.run(cfg, "install", "one", "two"), 0)
	for _, d := range []string{"/one", "/two"} {
		if _, err := os.Stat(optDir + d); err != nil {
			t.Error(err)
		}
	}
}

func TestGitFolderNeedsRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	s := newFakeOS(t)
	if err := os.Chmod(optDir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(optDir, 0o755) //nolint:errcheck
	cfg := catalog(t, map[string]*string{"packages/tools.yaml": ptr("tools:\n  - {name: one, installer: git, repo: o/one}\n")})
	s.set("fail", "sudo chown*")
	r := s.run(cfg, "install", "one")
	wantCode(t, r, 1)
	mustContain(t, r, optDir, "one")
	s.wantChanges("sudo mkdir -p "+optDir, fmt.Sprintf("sudo chown %d:%d %s", os.Getuid(), os.Getgid(), optDir))
}
