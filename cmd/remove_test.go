package cmd

// Removing goes by what the state recorded. The catalog's name for a tool is
// often not the one its installer knows, and its entry may have changed since.

import (
	"os"
	"strings"
	"testing"
)

// wantGone checks that none of a tool's commands are left.
func (s *fakeOS) wantGone(tool string, bins []string) {
	s.t.Helper()
	for _, b := range bins {
		if _, err := os.Lstat(b); err == nil {
			s.t.Errorf("%s is still there", b)
		}
	}
	if s.recorded(tool) {
		s.t.Errorf("%s is still recorded:\n%s", tool, s.state())
	}
}

func TestRemoveWithOtherNames(t *testing.T) {
	const tools = `tools:
  - {name: certipy, installer: pipx, repo: ly4k/Certipy}
  - {name: ligolo-ng, installer: go, repo: nicocha30/ligolo-ng/cmd/proxy}
  - {name: rust-scan, installer: cargo, package: rustscan}
  - {name: many, installer: go, package: "github.com/o/many/...@master"}
`
	changed := strings.NewReplacer("ly4k/Certipy", "someone/fork", "cmd/proxy", "cmd/agent", "rustscan", "rustscan2",
		"o/many/...", "o/other").Replace(tools)
	cmds := map[string]string{
		"certipy":   "pipx uninstall certipy-ad",
		"ligolo-ng": "",
		"rust-scan": "cargo uninstall rustscan",
		"many":      "",
	}
	setup := func(t *testing.T) *fakeOS {
		t.Helper()
		s := newFakeOS(t)
		s.set("provides", "git+https://github.com/ly4k/Certipy certipy-ad certipy", "github.com/nicocha30/ligolo-ng/cmd/proxy proxy proxy",
			"rustscan rustscan rustscan", "github.com/o/many/... many one two")
		wantCode(t, s.run(catalog(t, map[string]*string{"packages/tools.yaml": ptr(tools)}), "install", "certipy", "ligolo-ng", "rust-scan", "many"), 0)
		return s
	}

	for name, tc := range map[string]struct {
		catalog string
		old     bool // the state is from berserk 0.6
	}{
		"same catalog":            {tools, false},
		"entries changed":         {changed, false},
		"entries gone":            {"tools:\n  - {name: x, installer: cargo}\n", false},
		"state from an older one": {tools, true},
	} {
		t.Run(name, func(t *testing.T) {
			s := setup(t)
			bins := map[string][]string{}
			for tool := range cmds {
				bins[tool] = s.entry(tool).Bins
				if len(bins[tool]) == 0 {
					t.Fatalf("no commands recorded for %s", tool)
				}
			}
			if tc.old {
				s.forgetDetails()
			}
			cfg := catalog(t, map[string]*string{"packages/tools.yaml": ptr(tc.catalog)})
			s.clear("log")
			for tool, cmd := range cmds {
				r := s.run(cfg, "remove", tool)
				wantCode(t, r, 0)
				mustContain(t, r, tool+" removed")
				if cmd == "" {
					s.wantChanges()
				} else {
					s.wantChanges(cmd)
				}
				s.wantGone(tool, bins[tool])
			}
		})
	}
}

func TestRemoveEveryBackend(t *testing.T) {
	gone := catalog(t, map[string]*string{"packages/tools.yaml": ptr("tools:\n  - {name: x, installer: cargo}\n")})
	for name, c := range backendCases() {
		if c.remove == nil {
			continue
		}
		t.Run(name+"/not in the catalog any more", func(t *testing.T) {
			s, cfg := c.begin(t)
			wantCode(t, s.run(cfg, "install", "-y", c.tool), 0)
			bins := s.entry(c.tool).Bins
			s.clear("log")
			r := s.run(gone, "remove", "-y", "--dry-run", c.tool)
			wantCode(t, r, 0)
			mustNotContain(t, r, "system fallback")
			s.wantChanges()

			r = s.run(gone, "remove", "-y", c.tool)
			wantCode(t, r, 0)
			mustContain(t, r, c.tool+" removed")
			s.wantChanges(c.remove.runs...)
			s.wantGone(c.tool, bins)
		})
		t.Run(name+"/deleted by hand", func(t *testing.T) {
			s, cfg := c.begin(t)
			wantCode(t, s.run(cfg, "install", "-y", c.tool), 0)
			// Everything but the state.
			wantCode(t, s.sh(`rm -rf "$FAKE/db" ~/.local/bin ~/.local/lib ~/.local/share ~/go ~/.cargo "$FAKE/usr/bin/scanner" "${FAKE_OPT:?}"/*`), 0)
			r := s.run(cfg, "remove", "-y", c.tool)
			wantCode(t, r, 0)
			mustContain(t, r, "was already gone")
			mustNotContain(t, r, c.tool+" removed")
			if s.recorded(c.tool) {
				t.Error("still recorded")
			}
		})
		t.Run(name+"/never installed", func(t *testing.T) {
			s, cfg := c.begin(t)
			r := s.run(cfg, "remove", "-y", c.tool)
			wantCode(t, r, 1)
			mustContain(t, r, "failed to remove "+c.tool)
			mustNotContain(t, r, c.tool+" removed", "already gone")
		})
	}
}

func TestRemoveAfterTheInstallerChanged(t *testing.T) {
	s := newFakeOS(t)
	entry := func(y string) string {
		return catalog(t, map[string]*string{"packages/tools.yaml": ptr("tools:\n  - {name: ffuf, " + y + "}\n")})
	}
	wantCode(t, s.run(entry("installer: go, package: github.com/ffuf/ffuf/v2@latest"), "install", "ffuf"), 0)
	bins := s.entry("ffuf").Bins
	wantCode(t, s.run(entry("installer: binary, repo: ffuf/ffuf"), "remove", "ffuf"), 0)
	s.wantGone("ffuf", bins)
}

// After an update there are two versions of a gem, and a plain `gem uninstall`
// only asks which, removes neither, and exits 0.
func TestRemoveUpdatedGem(t *testing.T) {
	s, cfg := backendCases()["gem with another package name"].begin(t)
	wantCode(t, s.run(cfg, "install", "wp"), 0)
	bins := s.entry("wp").Bins
	s.set("latest", "wpscan 2.0.0")
	wantCode(t, s.run(cfg, "update", "wp"), 0)
	wantCode(t, s.run(cfg, "remove", "wp"), 0)
	s.wantGone("wp", bins)
}

func TestRemoveBinaryFromRootsFolder(t *testing.T) {
	s, cfg := backendCases()["binary"].begin(t)
	s.readOnly("usr/bin")
	wantCode(t, s.run(cfg, "install", "scanner"), 0)
	bins := s.entry("scanner").Bins
	s.clear("log")
	wantCode(t, s.run(cfg, "remove", "scanner"), 0)
	s.wantChanges("sudo rm -f -- " + bins[0])
	s.wantGone("scanner", bins)
}

func TestRemoveCustomTool(t *testing.T) {
	const install = "steps: ['mkdir -p ~/.local/bin', 'printf \"#!/bin/sh\\n\" > ~/.local/bin/own-cli', 'chmod +x ~/.local/bin/own-cli', 'touch ~/own.conf']"
	entry := func(more string) string {
		return catalog(t, map[string]*string{"packages/tools.yaml": ptr("tools:\n  - {name: own, installer: custom, bins: [own-cli], " + install + more + "}\n")})
	}
	const bin, conf = "home/.local/bin/own-cli", "home/own.conf"
	good := ", remove_steps: ['dir=~/.local/bin', 'rm \"$dir/own-cli\"', 'rm ~/own.conf']"
	installed := func(t *testing.T) *fakeOS {
		t.Helper()
		s := newFakeOS(t)
		wantCode(t, s.run(entry(""), "install", "own"), 0)
		return s
	}

	t.Run("runs remove_steps in one shell", func(t *testing.T) {
		s := installed(t)
		r := s.run(entry(good), "remove", "own")
		wantCode(t, r, 0)
		mustContain(t, r, "own removed", "[custom step 2/3]")
		if s.exists(bin) || s.exists(conf) || s.recorded("own") {
			t.Error("something is left")
		}
	})
	t.Run("a failing step", func(t *testing.T) {
		s := installed(t)
		r := s.run(entry(", remove_steps: ['false', 'rm ~/.local/bin/own-cli']"), "remove", "own")
		wantCode(t, r, 1)
		mustContain(t, r, "step 1 of 2 failed")
		mustNotContain(t, r, "own removed")
		if !s.exists(bin) || !s.recorded("own") {
			t.Error("it's still there, so it should still be recorded")
		}
	})
	t.Run("steps that leave the command behind", func(t *testing.T) {
		s := installed(t)
		r := s.run(entry(", remove_steps: ['rm ~/own.conf']"), "remove", "own")
		wantCode(t, r, 1)
		mustContain(t, r, s.path(bin)+" is still there")
		if !s.recorded("own") {
			t.Error("forgotten although it's still there")
		}
	})
	t.Run("without remove_steps", func(t *testing.T) {
		s := installed(t)
		r := s.run(entry(""), "remove", "own")
		wantCode(t, r, 1)
		mustContain(t, r, "by hand", s.path(bin))
		mustNotContain(t, r, "own removed")
		if !s.recorded("own") {
			t.Error("forgotten although it's still there")
		}

		// What it said to do. Now berserk can tell.
		s.clear(bin)
		r = s.run(entry(""), "remove", "own")
		wantCode(t, r, 0)
		mustContain(t, r, "already gone")
		if s.recorded("own") {
			t.Error("still recorded")
		}
	})
	t.Run("deleted by hand, state from berserk 0.6", func(t *testing.T) {
		s := installed(t)
		s.forgetDetails()
		s.clear(bin)
		r := s.run(entry(""), "remove", "own")
		wantCode(t, r, 0)
		mustContain(t, r, "already gone")
	})
	t.Run("deleted by hand, with leftovers", func(t *testing.T) {
		s := installed(t)
		s.clear(bin)
		wantCode(t, s.run(entry(", remove_steps: ['rm ~/own.conf', 'rm ~/.local/bin/own-cli']"), "remove", "own"), 0)
		if s.exists(conf) || s.recorded("own") {
			t.Error("something is left")
		}
	})
	t.Run("never installed", func(t *testing.T) {
		s := newFakeOS(t)
		r := s.run(entry(", remove_steps: ['touch ~/ran']"), "remove", "own")
		wantCode(t, r, 1)
		mustNotContain(t, r, "own removed")
		if s.exists("home/ran") {
			t.Error("ran the steps for a tool that isn't there")
		}
	})
	t.Run("the entry uses another installer now", func(t *testing.T) {
		s := installed(t)
		cfg := catalog(t, map[string]*string{"packages/tools.yaml": ptr("tools:\n  - {name: own, installer: cargo" + good + "}\n")})
		wantCode(t, s.run(cfg, "remove", "own"), 0)
		if s.exists(bin) || s.recorded("own") {
			t.Error("something is left")
		}
	})
	t.Run("not in the catalog any more", func(t *testing.T) {
		s := installed(t)
		r := s.run(catalog(t, nil), "remove", "own")
		wantCode(t, r, 1)
		mustContain(t, r, "by hand", s.path(bin))
	})
}
