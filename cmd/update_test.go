package cmd

import (
	"slices"
	"strings"
	"testing"
)

const updateTestTools = `tools:
  - {name: scan, installer: cargo, aliases: [sc], profiles: [recon]}
  - {name: webtool, installer: pipx, repo: o/webtool, profiles: [recon]}
  - {name: wp, installer: gem, package: wpscan, profiles: [recon]}
  - {name: exif, installer: system, arch_package: perl-image-exiftool, profiles: [recon]}
  - {name: nmap, installer: system, profiles: [recon]}
  - {name: lonely, installer: cargo, profiles: [empty]}
`

func updateSystemForTest(t *testing.T) (*fakeOS, string) {
	t.Helper()
	s := newFakeOS(t)
	s.set("repo-packages", "perl-image-exiftool", "nmap")
	return s, catalog(t, map[string]*string{
		"packages/tools.yaml": ptr(updateTestTools),
		"profiles.yaml":       ptr("profiles:\n  - {name: recon, description: x}\n  - {name: empty, description: x}\n"),
	})
}

func TestUpdateOnlyUpdates(t *testing.T) {
	t.Run("a tool that isn't installed", func(t *testing.T) {
		s, cfg := updateSystemForTest(t)
		wantCode(t, s.run(cfg, "install", "scan"), 0)
		s.clear("log")
		for _, args := range [][]string{{"wp"}, {"scan", "wp"}, {"nmap"}, {"--dry-run", "wp"}} {
			r := s.run(cfg, append([]string{"update", "-y"}, args...)...)
			wantCode(t, r, 1)
			tool := args[len(args)-1]
			mustContain(t, r, tool, "berserk install "+tool)
			mustNotContain(t, r, "updated", "Usage:")
			s.wantChanges() // nor the others, as with an unknown name
		}
		wantCode(t, s.run(cfg, "update", "sc"), 0) // by alias
	})
	t.Run("a pacman tool berserk didn't install", func(t *testing.T) {
		s, cfg := updateSystemForTest(t)
		wantCode(t, s.sh("sudo pacman -S nmap"), 0)
		s.clear("log")
		s.set("latest", "nmap 2.0.0")
		wantCode(t, s.run(cfg, "update", "-y", "nmap"), 0)
		s.wantChanges("sudo pacman -Syu --noconfirm")
		mustContain(t, s.sh("nmap"), "2.0.0")
		if s.recorded("nmap") {
			t.Error("recorded a tool berserk didn't install")
		}
	})
	t.Run("a profile", func(t *testing.T) {
		s, cfg := updateSystemForTest(t)
		wantCode(t, s.run(cfg, "install", "scan", "webtool"), 0)
		s.clear("log")
		r := s.run(cfg, "update", "--profile", "recon")
		wantCode(t, r, 0)
		got := s.changes()
		slices.Sort(got)
		want := []string{"cargo install --force scan", "pipx install --force git+https://github.com/o/webtool"}
		if !slices.Equal(got, want) {
			t.Errorf("commands run: %q", got)
		}
		mustContain(t, r, "Not installed, skipped: ", "wp")

		s.clear("log")
		r = s.run(cfg, "update", "--profile", "empty")
		wantCode(t, r, 0)
		mustContain(t, r, "Nothing from profile empty is installed")
		s.wantChanges()
	})
}

func TestUpdateRunsPacmanOnce(t *testing.T) {
	s, cfg := updateSystemForTest(t)
	wantCode(t, s.run(cfg, "install", "-y", "exif", "nmap", "scan"), 0)
	s.set("latest", "nmap 2.0.0", "perl-image-exiftool 2.0.0", "scan 2.0.0")
	s.clear("log")
	r := s.run(cfg, "update", "-y", "scan", "exif", "nmap")
	wantCode(t, r, 0)
	mustContain(t, r, "exif updated", "nmap updated", "scan updated")
	// The system first: the others may be built against it.
	s.wantChanges("sudo pacman -Syu --noconfirm", "cargo install --force scan")
	mustContain(t, s.sh("nmap"), "2.0.0")

	s.set("fail", "sudo pacman*")
	r = s.run(cfg, "update", "-y", "scan", "exif", "nmap")
	wantCode(t, r, 1)
	mustContain(t, r, "2 update(s) failed", "scan updated")
	mustNotContain(t, r, "exif updated", "nmap updated")
}

// Without the state, berserk can't tell what's installed. It used to update
// every tool in the catalog instead.
func TestUpdateWithAnUnreadableState(t *testing.T) {
	broken := func(t *testing.T) (*fakeOS, string) {
		s, cfg := sweepSystem(t)
		s.clear("home/state/berserk/installed.yaml")
		s.set("home/state/berserk/installed.yaml", "tools: [broken")
		return s, cfg
	}
	for _, line := range []string{"--tools", "--backend go", "webtool", "--tools --dry-run"} {
		t.Run(line, func(t *testing.T) {
			s, cfg := broken(t)
			r := s.run(cfg, append([]string{"update"}, strings.Fields(line)...)...)
			wantCode(t, r, 1)
			mustContain(t, r, "installed.yaml")
			s.wantChanges()
		})
	}
	t.Run("the system is still updated", func(t *testing.T) {
		s, cfg := broken(t)
		r := s.run(cfg, "update", "-y")
		wantCode(t, r, 1)
		mustContain(t, r, "tools weren't updated", "installed.yaml")
		s.wantChanges("sudo pacman -Syu --noconfirm", "paru --version", "paru -Qua")
	})
}

// `gem update` exits 0 for a gem that isn't there.
func TestUpdateBringsBackADeletedGem(t *testing.T) {
	for _, args := range [][]string{{"update", "wp"}, {"update", "--backend", "gem"}} {
		s, cfg := updateSystemForTest(t)
		wantCode(t, s.run(cfg, "install", "wp"), 0)
		wantCode(t, s.sh("gem uninstall wpscan"), 0)
		wantCode(t, s.run(cfg, args...), 0)
		if !s.exists("home/.local/share/gem/ruby/3.4.0/bin/wpscan") {
			t.Errorf("%v: said it was updated, but it isn't there", args)
		}
	}
}

// cargo-update is a separate package. Without it, cargo itself can still update
// berserk's tools, just not everything the user has.
func TestUpdateWithoutCargoUpdate(t *testing.T) {
	t.Run("no cargo tools", func(t *testing.T) {
		s, cfg := updateSystemForTest(t)
		wantCode(t, s.run(cfg, "update", "--tools"), 0)
		s.wantChanges("pipx upgrade-all")
	})
	t.Run("with one", func(t *testing.T) {
		s, cfg := updateSystemForTest(t)
		wantCode(t, s.run(cfg, "install", "scan"), 0)
		s.set("latest", "scan 2.0.0")
		s.clear("log")
		wantCode(t, s.run(cfg, "update", "--backend", "cargo"), 0)
		s.wantChanges("cargo install scan")
		mustContain(t, s.sh("scan"), "2.0.0")
		if v := s.entry("scan").Version; v != "2.0.0" {
			t.Errorf("recorded %s", v)
		}
	})
}
