package cmd

// Pacman packages that profiles and categories list without a tool entry.

import (
	"slices"
	"strings"
	"testing"
)

func packagesCatalog(t *testing.T, s *fakeOS, tools string) string {
	t.Helper()
	return catalog(t, map[string]*string{
		"packages/tools.yaml": ptr("tools:\n" + tools),
		"profiles.yaml": ptr(`profiles:
  - {name: recon, packages: [nmap, masscan]}
  - {name: all-in, includes: [recon], packages: [hydra]}
`),
		"categories.yaml": ptr(`categories:
  - {name: network, packages: [nmap]}
  - {name: other}
`),
		"config.yaml": ptr("parallel: true\ninstall_dir: " + s.path("usr/bin") + "\n"),
	})
}

const ownEntries = "  - {name: crate, installer: cargo, profiles: [recon], category: [network]}\n  - {name: wire, installer: system, arch_package: wireshark-qt, profiles: [recon]}\n"

func packagesSystem(t *testing.T) (*fakeOS, string) {
	t.Helper()
	s := newFakeOS(t)
	s.set("repo-packages", "nmap", "masscan", "hydra", "wireshark-qt", "extra")
	return s, packagesCatalog(t, s, ownEntries)
}

func TestPackagesInProfilesAndCategories(t *testing.T) {
	t.Run("a profile, with one pacman call", func(t *testing.T) {
		s, cfg := packagesSystem(t)
		r := s.run(cfg, "install", "--profile", "all-in")
		wantCode(t, r, 0)
		got := s.changes()
		slices.Sort(got)
		if len(got) != 2 || got[0] != "cargo install crate" || !strings.HasPrefix(got[1], "sudo pacman -S --needed ") || len(strings.Fields(got[1])) != 8 {
			t.Errorf("ran %q", got)
		}
		for _, tool := range []string{"nmap", "masscan", "hydra", "wire", "crate"} {
			if s.entry(tool).Installer == "" {
				t.Errorf("%s isn't recorded", tool)
			}
			if n := strings.Count(r.stdout, " "+tool+" installed\n"); n != 1 {
				t.Errorf("reported %s %d times", tool, n)
			}
		}
	})
	t.Run("a category", func(t *testing.T) {
		s, cfg := packagesSystem(t)
		wantCode(t, s.run(cfg, "install", "--category", "network"), 0)
		if !s.exists("db/pacman/nmap") || s.exists("db/pacman/masscan") || !s.exists("db/cargo/crate") {
			t.Error("installed the wrong ones")
		}
	})
	t.Run("like any other tool", func(t *testing.T) {
		s, cfg := packagesSystem(t)
		wantCode(t, s.run(cfg, "install", "nmap"), 0)
		s.wantChanges("sudo pacman -S --needed nmap")
		wantCode(t, s.run(cfg, "update", "-y", "nmap"), 0)
		s.wantChanges("sudo pacman -Syu --noconfirm")
		wantCode(t, s.run(cfg, "update", "--profile", "recon"), 0)
		s.wantChanges("sudo pacman -Syu")
		wantCode(t, s.run(cfg, "remove", "nmap"), 0)
		s.wantChanges("sudo pacman -Rns nmap")
		if s.entry("nmap").Installer != "" {
			t.Error("still recorded")
		}
	})
	t.Run("descriptions come from pacman", func(t *testing.T) {
		s, cfg := packagesSystem(t)
		s.set("descriptions", "nmap Scans whole networks", "wireshark-qt Looks at packets")
		mustContain(t, s.run(cfg, "list"), "nmap", "network", "Scans whole networks", "Looks at packets", "masscan")
		mustNotContain(t, s.run(cfg, "list"), "in a later repo") // pacman takes the first
		mustContain(t, s.run(cfg, "search", "whole net"), "nmap")
		mustContain(t, s.run(cfg, "search", "--profile", "all-in", "looks at"), "wire")
		mustContain(t, s.run(cfg, "search", "info", "nmap"), "Scans whole networks", "recon", "network")
		mustContain(t, s.run(cfg, "list", "--profiles"), "recon", "4") // nmap, masscan, crate, wire
		s.wantChanges()
	})
	t.Run("pacman can't tell", func(t *testing.T) {
		s, cfg := packagesSystem(t)
		s.set("fail", "pacman*")
		r := s.run(cfg, "list")
		wantCode(t, r, 0)
		mustContain(t, r, "nmap")
	})
}

func TestOnePacmanCallProblems(t *testing.T) {
	t.Run("one isn't in the repos", func(t *testing.T) {
		s, _ := packagesSystem(t)
		cfg := packagesCatalog(t, s, ownEntries+"  - {name: gone, installer: system, profiles: [recon]}\n")
		r := s.run(cfg, "install", "--profile", "recon")
		wantCode(t, r, 1)
		mustContain(t, r, "gone: pacman's repos don't have it", "1 tool(s) failed", "nmap installed", "masscan installed")
		if s.entry("gone").Installer != "" {
			t.Error("recorded")
		}
	})
	t.Run("pacman fails", func(t *testing.T) {
		s, cfg := packagesSystem(t)
		s.set("fail", "sudo pacman -S *")
		r := s.run(cfg, "install", "--profile", "recon")
		wantCode(t, r, 1)
		mustContain(t, r, "3 tool(s) failed", "crate installed")
		mustNotContain(t, r, "nmap installed")
		n := 0
		for _, l := range s.changes() {
			if strings.Contains(l, "pacman -S ") {
				n++
			}
		}
		if n != 1 {
			t.Errorf("asked pacman %d times", n)
		}
	})
	t.Run("names on the command line", func(t *testing.T) {
		s, cfg := packagesSystem(t)
		wantCode(t, s.run(cfg, "install", "nmap", "extra", "crate"), 0) // extra isn't in the catalog
		got := s.changes()
		if !slices.Contains(got, "sudo pacman -S --needed nmap extra") {
			t.Errorf("ran %q", got)
		}
		if s.entry("nmap").Installer == "" || s.entry("extra").Installer != "" {
			t.Errorf("state:\n%s", s.state())
		}
	})
	t.Run("a tool that moves to pacman", func(t *testing.T) {
		s := probeSystem(t)
		s.set("repo-packages", "extra")
		wantCode(t, s.run(probeCatalog(t, s, probeEntries["go"]), "install", "probe"), 0)
		wantCode(t, s.run(probeCatalog(t, s, probeEntries["system"]), "install", "probe", "extra"), 0)
		if c := s.copies(); len(c) != 1 || s.entry("probe").Installer != "system" {
			t.Errorf("found %q", c)
		}
	})
	t.Run("needed packages come too", func(t *testing.T) {
		s, _ := packagesSystem(t)
		cfg := packagesCatalog(t, s, ownEntries+"  - {name: hydra2, installer: system, arch_package: extra, profiles: [recon], depends: {arch: [hydra]}}\n")
		wantCode(t, s.run(cfg, "install", "--profile", "recon"), 0)
		if !s.exists("db/pacman/hydra") || !s.exists("db/pacman/extra") {
			t.Error("not installed")
		}
	})
	t.Run("a dry run", func(t *testing.T) {
		s, cfg := packagesSystem(t)
		r := s.run(cfg, "install", "--profile", "recon", "--dry-run")
		wantCode(t, r, 0)
		mustContain(t, r, "would install nmap via system", "would install masscan via system")
		s.wantChanges()
	})
}

func TestPackagesValidation(t *testing.T) {
	for entry, want := range map[string]string{
		"{name: nmap, installer: cargo}":                         `package "nmap" of profile recon, category network also has a tool entry (nmap)`,
		"{name: x, aliases: [masscan], installer: cargo}":        `package "masscan" of profile recon also has a tool entry (x)`,
		"{name: scan, installer: system, arch_package: masscan}": `package "masscan" of profile recon also has a tool entry (scan)`,
	} {
		s := newFakeOS(t)
		r := s.run(packagesCatalog(t, s, "  - "+entry+"\n"), "list")
		wantCode(t, r, 1)
		mustContain(t, r, want)
	}
	for _, name := range []string{"''", "a/b", "-Syu"} {
		r := bk(t, catalog(t, map[string]*string{"profiles.yaml": ptr("profiles:\n  - {name: p, packages: [" + name + "]}\n")}), "list")
		wantCode(t, r, 1)
		mustContain(t, r, "isn't a pacman package name")
	}
}
