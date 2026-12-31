package cmd

// Variables from the catalog: env and vm_env.

import (
	"os"
	"strings"
	"testing"
)

// envProgram says what it was started with.
const envProgram = `#!/bin/sh
echo "one=${ONE-unset} two=${TWO-unset} args=$# $1"
`

const envBin, envReal = "usr/bin/scanner", "usr/local/lib/berserk/scanner/scanner"

func envCatalog(t *testing.T, s *fakeOS, fields string) string {
	t.Helper()
	return assetCatalog(t, s, "asset_pattern: scanner_linux"+fields)
}

// inVM makes systemd-detect-virt find a virtual machine.
func (s *fakeOS) inVM() {
	s.t.Helper()
	if err := os.WriteFile(s.path("fakes/systemd-detect-virt"), []byte("#!/bin/sh\n[ \"$*\" = '-q --vm' ]\n"), 0o755); err != nil {
		s.t.Fatal(err)
	}
}

func (s *fakeOS) downloads() (n int) {
	for _, r := range github.asked() {
		if strings.HasPrefix(r, "/download/") {
			n++
		}
	}
	return n
}

func TestEnv(t *testing.T) {
	for _, root := range []bool{false, true} {
		s := newFakeOS(t)
		if root {
			s.readOnly("usr/bin")
			if err := os.MkdirAll(s.path("usr/local/lib/berserk"), 0o755); err != nil {
				t.Fatal(err)
			}
			s.readOnly("usr/local/lib/berserk")
		}
		github.release("o/scanner", asset{"scanner_linux", envProgram})
		cfg := envCatalog(t, s, `, env: {ONE: 1, TWO: "it's $HOME"}, vm_env: {TWO: vm}`)
		wantCode(t, s.run(cfg, "install", "scanner"), 0)
		mustContain(t, s.sh("scanner 'a b'"), "one=1 two=it's $HOME args=1 a b")
		mustContain(t, s.sh("ONE= TWO=mine scanner"), "one= two=mine args=0")
		mustContain(t, s.run(cfg, "search", "info", "scanner"), "ONE=1", "TWO=vm")
		s.inVM()
		mustContain(t, s.sh("scanner"), "one=1 two=vm")
		mustContain(t, s.sh("TWO=mine scanner"), "two=mine")

		if n := len(s.entry("scanner").Programs); n != 1 {
			t.Errorf("%d programs recorded", n)
		}
		mustNotContain(t, s.run(cfg, "update", "--tools"), "variables")

		// A new release keeps them.
		github.tag("o/scanner", "v2.0.0")
		github.release("o/scanner", asset{"scanner_linux", envProgram + "echo new\n"})
		wantCode(t, s.run(cfg, "update", "--tools"), 0)
		mustContain(t, s.sh("scanner"), "one=1 two=vm", "new")

		bins := s.entry("scanner").Bins
		wantCode(t, s.run(cfg, "remove", "scanner"), 0)
		s.wantGone("scanner", bins)
		if s.exists("usr/local/lib/berserk/scanner") {
			t.Error("the program's folder is still there")
		}
	}
}

// Changes in the catalog reach installed tools, without a download.
func TestEnvChanges(t *testing.T) {
	s := newFakeOS(t)
	github.release("o/scanner", asset{"scanner_linux", envProgram})
	plain := envCatalog(t, s, "")
	wantCode(t, s.run(plain, "install", "scanner"), 0)
	mustContain(t, s.sh("scanner"), "one=unset")

	change := func(cfg, want string) {
		t.Helper()
		mustContain(t, s.run(cfg, "update", "--tools", "--dry-run"), "would change the variables scanner starts with")
		r := s.run(cfg, "update", "--tools")
		wantCode(t, r, 0)
		mustContain(t, r, "scanner starts with the catalog's new variables")
		mustContain(t, s.sh("scanner"), want)
		mustNotContain(t, s.run(cfg, "update", "--tools"), "variables")
	}
	one := envCatalog(t, s, ", env: {ONE: 1}")
	change(one, "one=1 two=unset")
	change(envCatalog(t, s, ", env: {TWO: 2}"), "one=unset two=2")
	change(one, "one=1 two=unset")

	// berserk 0.8 drops what it doesn't know from the state. The script must not
	// be taken for the program: it would start itself for ever.
	file := s.path("home/state/berserk/installed.yaml")
	text, _, ok := strings.Cut(s.read("home/state/berserk/installed.yaml"), "        programs:")
	if !ok {
		t.Fatal("no programs recorded")
	}
	if err := os.WriteFile(file, []byte(text+"        version: v1.0.0\n        updated: 2026-12-31T10:00:00Z\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	change(one, "one=1 two=unset")

	change(plain, "one=unset two=unset")
	if s.exists(envReal) || s.read(envBin) != envProgram && s.read(envBin) != strings.TrimSpace(envProgram) {
		t.Error("the program isn't back in its place")
	}
	if n := s.downloads(); n != 1 {
		t.Errorf("%d downloads, want 1", n)
	}
}

func TestEnvAppImage(t *testing.T) {
	s := newFakeOS(t)
	github.release("o/scanner", asset{"Scanner.AppImage", usual(t, "1.0")})
	plain, env := assetCatalog(t, s, "asset_pattern: '*.AppImage'"), assetCatalog(t, s, "asset_pattern: '*.AppImage', vm_env: {ONE: 1}")
	wantCode(t, s.run(env, "install", "scanner"), 0)
	mustContain(t, s.sh("scanner"), "running 1.0")
	s.wantFiles(menuFile, iconFile)
	mustContain(t, result{stdout: s.read(menuFile)}, "Exec="+s.entry("scanner").Bins[0]+" ")

	for _, cfg := range []string{plain, env} {
		wantCode(t, s.run(cfg, "update", "--tools"), 0)
		mustContain(t, s.sh("scanner"), "running 1.0")
		s.wantFiles(menuFile, iconFile)
	}
	wantCode(t, s.run(env, "remove", "scanner"), 0)
	s.wantFiles()
	if s.exists(envReal) || s.exists(envBin) {
		t.Error("the program is still there")
	}
}

func TestEnvBadName(t *testing.T) {
	s := newFakeOS(t)
	r := s.run(envCatalog(t, s, `, env: {"A;B": 1}`), "list")
	wantCode(t, r, 1)
	mustContain(t, r, `"A;B" can't be the name of a variable`)
}
