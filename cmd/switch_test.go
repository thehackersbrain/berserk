package cmd

// A tool whose catalog entry moved to another installer, and links for sudo.

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// probeEntries is one tool with one command, installed in every way.
var probeEntries = map[string]string{
	"pipx":   "installer: pipx, repo: o/probe",
	"cargo":  "installer: cargo",
	"go":     "installer: go, repo: o/probe",
	"gem":    "installer: gem",
	"npm":    "installer: npm",
	"binary": "installer: binary, repo: o/probe",
	"git":    "installer: git, repo: o/probe, runtime: python, entry_scripts: [probe.py]",
	"system": "installer: system",
	"custom": `installer: custom, steps: ['mkdir -p ~/.local/bin', 'printf "#!/bin/sh\necho probe from custom\n" > ~/.local/bin/probe', 'chmod +x ~/.local/bin/probe'], remove_steps: ['rm -f ~/.local/bin/probe']`,
}

func probeSystem(t *testing.T) *fakeOS {
	t.Helper()
	s := newFakeOS(t)
	s.set("repo-packages", "probe")
	s.set("upstream/probe/probe.py", "print()")
	github.release("o/probe", asset{"probe", "#!/bin/sh\necho probe from binary\n"})
	wantCode(t, s.sh("cargo install cargo-update"), 0)
	return s
}

func probeCatalog(t *testing.T, s *fakeOS, fields string) string {
	t.Helper()
	return catalog(t, map[string]*string{
		"packages/tools.yaml": ptr("tools:\n  - {name: probe, bins: [probe], " + fields + "}\n"),
		"config.yaml":         ptr("parallel: true\ninstall_dir: " + s.path("usr/local/bin") + "\n"),
	})
}

// copies returns every `probe` a shell or sudo could find.
func (s *fakeOS) copies() []string {
	var found []string
	for _, dir := range []string{
		s.path("usr/bin"), s.path("usr/local/bin"), s.home + "/go/bin", s.home + "/.local/bin", s.home + "/.cargo/bin",
		s.home + gemBin, filepath.Join(optDir, "bin"),
	} {
		files, _ := filepath.Glob(dir + "/probe*")
		found = append(found, files...)
	}
	return found
}

func TestSwitchInstaller(t *testing.T) {
	var kinds []string
	for k := range probeEntries {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	ways := [][]string{{"install", "-y", "probe"}, {"update", "-y", "probe"}, {"update", "-y", "--tools"}}
	n := 0
	for _, from := range kinds {
		for _, to := range kinds {
			if from == to {
				continue
			}
			args := ways[n%len(ways)]
			n++
			t.Run(from+" to "+to+" with "+args[0]+args[len(args)-1], func(t *testing.T) {
				s := probeSystem(t)
				wantCode(t, s.run(probeCatalog(t, s, probeEntries[from]), "install", "-y", "probe"), 0)
				before := s.copies()
				if len(before) != 1 {
					t.Fatalf("installed: %q", before)
				}
				entry := probeEntries[to]
				if from == "custom" {
					entry += ", remove_steps: ['rm -f ~/.local/bin/probe']"
				}
				r := s.run(probeCatalog(t, s, entry), args...)
				wantCode(t, r, 0)
				mustNotContain(t, r, "already installed via", "berserk remove")
				after := s.copies()
				if len(after) != 1 || s.entry("probe").Installer != to {
					t.Errorf("found %q, was %q; state:\n%s\n%s%s", after, before, s.state(), r.stdout, r.stderr)
				}
				if to != "git" { // it would run python
					want := map[string]string{"system": "pacman"}[to]
					if want == "" {
						want = to
					}
					mustContain(t, s.sh(after[0]), "from "+want)
				}
				if db, _ := filepath.Glob(s.path("db/*/probe")); len(db) > 1 && from != "go" { // go has no uninstall, so the fake keeps its note
					t.Errorf("still installed: %q", db)
				}
			})
		}
	}
}

func TestSwitchProblems(t *testing.T) {
	install := func(t *testing.T, kind string) *fakeOS {
		t.Helper()
		s := probeSystem(t)
		wantCode(t, s.run(probeCatalog(t, s, probeEntries[kind]), "install", "-y", "probe"), 0)
		return s
	}
	t.Run("the new install fails", func(t *testing.T) {
		for _, to := range []string{"cargo", "npm"} { // npm uses the same folder
			s := install(t, "pipx")
			s.set("fail", to+" install*probe*")
			wantCode(t, s.run(probeCatalog(t, s, probeEntries[to]), "update", "probe"), 1)
			mustContain(t, s.sh("probe"), "from pipx")
			if e := s.entry("probe"); e.Installer != "pipx" {
				t.Errorf("recorded %s", e.Installer)
			}
			if c := s.copies(); len(c) != 1 {
				t.Errorf("left %q", c)
			}
		}
	})
	t.Run("the old copy can't be removed", func(t *testing.T) {
		s := install(t, "pipx")
		cfg := probeCatalog(t, s, probeEntries["binary"])
		s.set("fail", "pipx uninstall*")
		r := s.run(cfg, "update", "probe")
		wantCode(t, r, 1)
		mustContain(t, r, "the old copy", "pipx")
		s.clear("fail")
		wantCode(t, s.run(cfg, "update", "probe"), 0) // tried again
		if c := s.copies(); len(c) != 1 || s.entry("probe").Installer != "binary" {
			t.Errorf("found %q", c)
		}
	})
	t.Run("a pacman package others need stays", func(t *testing.T) {
		s := install(t, "system")
		s.set("needed-by", "probe")
		s.clear("log")
		r := s.run(probeCatalog(t, s, probeEntries["binary"]), "update", "-y", "probe")
		wantCode(t, r, 0)
		mustContain(t, r, "other packages need")
		if !s.exists("db/pacman/probe") || s.entry("probe").Installer != "binary" {
			t.Errorf("state:\n%s", s.state())
		}
		mustContain(t, s.sh("probe"), "from binary") // /usr/local/bin comes first
	})
	t.Run("from an older berserk's state", func(t *testing.T) {
		for _, from := range []string{"go", "cargo", "pipx", "npm", "binary"} {
			s := install(t, from)
			s.forgetDetails()
			wantCode(t, s.run(probeCatalog(t, s, probeEntries["system"]), "update", "-y", "--tools"), 0)
			if c := s.copies(); len(c) != 1 || s.entry("probe").Installer != "system" {
				t.Errorf("%s: found %q", from, c)
			}
		}
	})
	t.Run("a script without remove_steps", func(t *testing.T) {
		s := probeSystem(t)
		steps, _, _ := strings.Cut(probeEntries["custom"], ", remove_steps")
		wantCode(t, s.run(probeCatalog(t, s, steps), "install", "probe"), 0)
		r := s.run(probeCatalog(t, s, probeEntries["binary"]), "update", "probe")
		wantCode(t, r, 0)
		mustContain(t, r, s.home+"/.local/bin/probe", "by hand")
		if s.entry("probe").Installer != "binary" {
			t.Error("not recorded")
		}
	})
	t.Run("both use the same path", func(t *testing.T) { // as bloodhound will
		s := probeSystem(t)
		custom := `installer: custom, steps: ['printf "#!/bin/sh\necho probe from custom\n" > ` + s.path("usr/local/bin/probe") + `', 'chmod +x ` + s.path("usr/local/bin/probe") + `']`
		remove := `, remove_steps: ['rm -f ` + s.path("usr/local/bin/probe") + `']`
		for _, steps := range []string{"", remove} {
			wantCode(t, s.run(probeCatalog(t, s, custom), "install", "probe"), 0)
			wantCode(t, s.run(probeCatalog(t, s, probeEntries["binary"]+steps), "update", "probe"), 0)
			mustContain(t, s.sh("probe"), "from binary")
			if s.entry("probe").Installer != "binary" {
				t.Error("not recorded")
			}
		}
	})
	t.Run("a dry run", func(t *testing.T) {
		s := install(t, "go")
		s.clear("log")
		r := s.run(probeCatalog(t, s, probeEntries["binary"]), "update", "--tools", "--dry-run")
		wantCode(t, r, 0)
		mustContain(t, r, "would move probe from go to binary")
		s.wantChanges()
	})
	t.Run("commands that are no longer in the entry", func(t *testing.T) {
		s := newFakeOS(t)
		github.release("o/probe", asset{"probe.tar.gz", tarGz(t, "probe", program("1"), "extra", program("1"))})
		cfg := func(bins string) string {
			return catalog(t, map[string]*string{
				"packages/tools.yaml": ptr("tools:\n  - {name: probe, installer: binary, repo: o/probe, bins: [" + bins + "]}\n"),
				"config.yaml":         ptr("install_dir: " + s.path("usr/local/bin") + "\n"),
			})
		}
		wantCode(t, s.run(cfg("probe, extra"), "install", "probe"), 0)
		wantCode(t, s.run(cfg("probe"), "update", "probe"), 0)
		if s.exists("usr/local/bin/extra") || !s.exists("usr/local/bin/probe") {
			t.Error("extra should be gone, and probe there")
		}
	})
}

func TestRootLinks(t *testing.T) {
	link := func(s *fakeOS) string { to, _ := os.Readlink(s.path("usr/local/bin/probe")); return to }
	real := func(s *fakeOS) string { return s.home + "/.local/bin/probe" }
	const root = ", root: true"

	t.Run("made, kept and removed", func(t *testing.T) {
		s := probeSystem(t)
		s.readOnly("usr/local/bin")
		cfg := probeCatalog(t, s, probeEntries["pipx"]+root)
		s.clear("log")
		wantCode(t, s.run(cfg, "install", "probe"), 0)
		at := filepath.Join(usrDir, "local/bin/probe")
		s.wantChanges("pipx install git+https://github.com/o/probe", "sudo ln -sfn -- "+strings.Replace(real(s), s.home, "~", 1)+" "+at)
		if link(s) != real(s) || !slices.Equal(s.entry("probe").Links, []string{at}) {
			t.Errorf("points to %q; state:\n%s", link(s), s.state())
		}
		s.clear("log")
		wantCode(t, s.run(cfg, "update", "probe"), 0)
		s.wantChanges("pipx install --force git+https://github.com/o/probe") // it's there already
		wantCode(t, s.run(cfg, "remove", "probe"), 0)
		if link(s) != "" {
			t.Error("the link is still there")
		}
	})
	t.Run("for tools that are already installed", func(t *testing.T) {
		for _, kind := range []string{"pipx", "go"} { // go is updated each time, pipx only for a new commit
			for _, args := range [][]string{{"update", "probe"}, {"update", "--tools"}} {
				s := probeSystem(t)
				wantCode(t, s.run(probeCatalog(t, s, probeEntries[kind]), "install", "probe"), 0)
				cfg := probeCatalog(t, s, probeEntries[kind]+root)
				wantCode(t, s.run(cfg, args...), 0)
				if to := link(s); to == "" || to != s.entry("probe").Bins[0] {
					t.Errorf("%s %v: points to %q", kind, args, to)
				}
				// And taken away again when the entry drops it.
				wantCode(t, s.run(probeCatalog(t, s, probeEntries[kind]), args...), 0)
				if link(s) != "" || len(s.entry("probe").Links) != 0 {
					t.Errorf("%s %v: still points to %q", kind, args, link(s))
				}
			}
		}
	})
	t.Run("a deleted link comes back", func(t *testing.T) {
		s := probeSystem(t)
		cfg := probeCatalog(t, s, probeEntries["pipx"]+root)
		wantCode(t, s.run(cfg, "install", "probe"), 0)
		s.clear("usr/local/bin/probe")
		wantCode(t, s.run(cfg, "update", "--tools"), 0)
		if link(s) != real(s) {
			t.Errorf("points to %q", link(s))
		}
	})
	t.Run("somebody else's file stays", func(t *testing.T) {
		s := probeSystem(t)
		s.set("usr/local/bin/probe", "mine")
		cfg := probeCatalog(t, s, probeEntries["pipx"]+root)
		r := s.run(cfg, "install", "probe")
		wantCode(t, r, 1)
		mustContain(t, r, "usr/local/bin/probe", "isn't berserk's", "sudo probe")
		wantCode(t, s.run(cfg, "remove", "probe"), 0) // it was installed, and recorded
		if s.read("usr/local/bin/probe") != "mine\n" {
			t.Error("touched the user's file")
		}
	})
	t.Run("the user put their own in the link's place", func(t *testing.T) {
		s := probeSystem(t)
		cfg := probeCatalog(t, s, probeEntries["pipx"]+root)
		wantCode(t, s.run(cfg, "install", "probe"), 0)
		s.clear("usr/local/bin/probe")
		s.set("usr/local/bin/probe", "mine")
		wantCode(t, s.run(cfg, "remove", "probe"), 0)
		if s.read("usr/local/bin/probe") != "mine\n" {
			t.Error("deleted the user's file")
		}
	})
	t.Run("not for what sudo finds anyway", func(t *testing.T) {
		for _, kind := range []string{"binary", "system"} {
			s := probeSystem(t)
			wantCode(t, s.run(probeCatalog(t, s, probeEntries[kind]+root), "install", "-y", "probe"), 0)
			if link(s) != "" || len(s.entry("probe").Links) != 0 {
				t.Errorf("%s: made a link", kind)
			}
		}
	})
	t.Run("switching to and from a real file in the same place", func(t *testing.T) {
		s := probeSystem(t)
		for _, kind := range []string{"go", "binary", "go", "pipx", "binary"} {
			wantCode(t, s.run(probeCatalog(t, s, probeEntries[kind]+root), "install", "probe"), 0)
			mustContain(t, s.sh(s.path("usr/local/bin/probe")), "from "+kind)
			if isLink := link(s) != ""; isLink == (kind == "binary") {
				t.Errorf("%s: link: %v", kind, isLink)
			}
		}
		if c := s.copies(); len(c) != 1 {
			t.Errorf("left %q", c)
		}
	})
	t.Run("a script that writes where the link is", func(t *testing.T) {
		s := probeSystem(t)
		at := s.path("usr/local/bin/probe")
		wantCode(t, s.run(probeCatalog(t, s, probeEntries["go"]+root), "install", "probe"), 0)
		custom := `installer: custom, steps: ['printf "#!/bin/sh\necho probe from custom\n" > ` + at + `', 'chmod +x ` + at + `']`
		wantCode(t, s.run(probeCatalog(t, s, custom), "update", "probe"), 0)
		mustContain(t, s.sh(at), "from custom") // not written through the link, and deleted with the old copy
		if c := s.copies(); len(c) != 1 {
			t.Errorf("left %q", c)
		}
	})
	t.Run("needs bins", func(t *testing.T) {
		r := bk(t, catalog(t, map[string]*string{"packages/tools.yaml": ptr("tools:\n  - {name: x, installer: cargo, root: true}\n")}), "list")
		wantCode(t, r, 1)
		mustContain(t, r, "'root' needs 'bins'")
	})
}

// A tool that ran with sudo leaves files of root's in its clone, such as
// Python's caches.
func TestRemoveAGitToolThatRanAsRoot(t *testing.T) {
	s := probeSystem(t)
	cfg := probeCatalog(t, s, probeEntries["git"])
	wantCode(t, s.run(cfg, "install", "probe"), 0)
	cache := filepath.Join(optDir, "probe/__pycache__")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "x.pyc"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cache, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(cache, 0o755) }) //nolint:errcheck
	s.clear("log")
	wantCode(t, s.run(cfg, "remove", "probe"), 0)
	s.wantChanges("sudo rm -rf -- " + filepath.Join(optDir, "probe"))
	if _, err := os.Stat(filepath.Join(optDir, "probe")); err == nil || len(s.copies()) != 0 {
		t.Error("still there")
	}
}
