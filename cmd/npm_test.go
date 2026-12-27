package cmd

// berserk 0.5.0 installed npm tools into /usr with sudo, next to pacman's own
// npm packages. Now they go in ~/.local, and the old copies move there.

import (
	"strings"
	"testing"
)

const (
	npmTools = "tools:\n  - {name: ai, installer: npm, package: \"@o/ai-cli@latest\"}\n  - {name: plain, installer: npm}\n"

	oldModule = "usr/lib/node_modules/@o/ai-cli"
	newModule = "home/.local/lib/node_modules/@o/ai-cli"
)

func npmUninstallOld() string { return "sudo npm uninstall -g --prefix " + usrDir + " @o/ai-cli" }
func npmOwnerCheck() string   { return "pacman -Qqo -- " + usrDir + "/lib/node_modules/@o/ai-cli" }

// npmFrom050 is a system where berserk 0.5.0 installed the tool "ai". npm's
// own packages come from pacman.
func npmFrom050(t *testing.T) (*fakeOS, string) {
	t.Helper()
	s := newFakeOS(t)
	wantCode(t, s.sh("sudo npm install -g npm semver && sudo npm install -g @o/ai-cli@latest"), 0)
	s.set("pacman-owns", "lib/node_modules/npm npm", "lib/node_modules/semver semver")
	s.set("home/state/berserk/installed.yaml", "tools:", "    ai:", "        installer: npm")
	s.set("latest", "@o/ai-cli 2.0.0", "semver 9.9.9", "npm 99.0.0")
	s.clear("log")
	return s, catalog(t, map[string]*string{"packages/tools.yaml": ptr(npmTools)})
}

func (s *fakeOS) wantMoved(moved bool) {
	s.t.Helper()
	if s.exists(oldModule) == moved || s.exists("usr/bin/ai-cli") == moved {
		s.t.Errorf("the old copy in /usr: want it gone: %v", moved)
	}
	if !strings.Contains(s.read("usr/lib/node_modules/semver/package.json"), "1.0.0") {
		s.t.Error("berserk touched pacman's npm packages")
	}
}

func TestNpmToolsMoveOutOfUsr(t *testing.T) {
	for _, args := range [][]string{
		{"update", "--tools"}, {"update", "--backend", "npm"}, {"update", "ai"}, {"install", "ai"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			s, cfg := npmFrom050(t)
			s.set("fail", "cargo install-update*") // not installed here
			r := s.run(cfg, args...)
			mustContain(t, r, "moved from "+usrDir)
			// The other backends run at the same time.
			var ours []string
			for _, c := range s.changes() {
				if strings.Contains(c, "@o/ai-cli") {
					ours = append(ours, c)
				}
			}
			got := strings.Join(ours, "\n")
			// The new copy first: a failure must not leave the user without it.
			if want := npmInstall + "@o/ai-cli@latest\n" + npmOwnerCheck() + "\n" + npmUninstallOld(); got != want {
				t.Errorf("commands run:\n%s\nwant:\n%s", got, want)
			}
			s.wantMoved(true)
			mustContain(t, s.sh("ai-cli"), "ai-cli 2.0.0")

			// The next time there's nothing left to move.
			s.clear("log")
			s.run(cfg, args...)
			if got := strings.Join(s.changes(), "\n"); strings.Contains(got, "sudo npm") {
				t.Errorf("moved again:\n%s", got)
			}
		})
	}
}

func TestNpmMoveFailures(t *testing.T) {
	t.Run("the new copy doesn't install", func(t *testing.T) {
		s, cfg := npmFrom050(t)
		s.set("fail", "npm install*")
		wantCode(t, s.run(cfg, "update", "ai"), 1)
		s.wantMoved(false)
		mustContain(t, s.sh("ai-cli"), "ai-cli 1.0.0") // still works
	})
	t.Run("the old copy can't be removed", func(t *testing.T) {
		s, cfg := npmFrom050(t)
		s.set("fail", "sudo npm uninstall*")
		r := s.run(cfg, "update", "ai")
		wantCode(t, r, 1)
		mustContain(t, r, "the old copy in "+usrDir)
		mustNotContain(t, r, "ai updated")
		s.wantMoved(false)

		s.clear("fail")
		wantCode(t, s.run(cfg, "update", "ai"), 0) // finishes the move
		s.wantMoved(true)
	})
}

// Only what berserk put in /usr may be taken out of it.
func TestNpmLeavesOtherCopiesInUsr(t *testing.T) {
	t.Run("pacman's", func(t *testing.T) { // extra/gemini-cli uses this folder too
		s, cfg := npmFrom050(t)
		s.set("pacman-owns", "lib/node_modules/@o/ai-cli ai-from-pacman")
		wantCode(t, s.run(cfg, "update", "ai"), 0)
		s.wantMoved(false)

		wantCode(t, s.run(cfg, "remove", "ai"), 0) // the one in ~/.local
		s.wantMoved(false)
		if s.exists(newModule) {
			t.Error("not removed from ~/.local")
		}

		r := s.run(cfg, "remove", "ai")
		wantCode(t, r, 1)
		mustContain(t, r, "belongs to the pacman package ai-from-pacman")
		s.wantMoved(false)
	})
	t.Run("one the user installed", func(t *testing.T) {
		s, cfg := npmFrom050(t)
		s.clear("home/state")
		wantCode(t, s.run(cfg, "install", "ai"), 0)
		s.wantMoved(false)
	})
	t.Run("when pacman can't say whose it is", func(t *testing.T) {
		s, cfg := npmFrom050(t)
		s.set("fail", "pacman -Qqo*")
		wantCode(t, s.run(cfg, "update", "ai"), 1)
		s.wantMoved(false)
	})
}

func TestNpmUpdateOnlyTouchesBerserksTools(t *testing.T) {
	s, cfg := npmFrom050(t)
	wantCode(t, s.run(cfg, "remove", "ai"), 0)
	s.clear("log")
	wantCode(t, s.run(cfg, "update", "--backend", "npm"), 0)
	s.wantChanges() // "plain" is in the catalog but not installed
	s.wantMoved(true)
}

func TestNpmRemove(t *testing.T) {
	const fromHome = "npm uninstall -g --prefix ~/.local @o/ai-cli"
	t.Run("from /usr", func(t *testing.T) {
		s, cfg := npmFrom050(t)
		r := s.run(cfg, "remove", "ai")
		wantCode(t, r, 0)
		mustContain(t, r, "ai removed")
		s.wantChanges(npmOwnerCheck(), npmUninstallOld())
		s.wantMoved(true)
		if s.recorded("ai") {
			t.Error("still recorded")
		}
	})
	t.Run("from both", func(t *testing.T) {
		s, cfg := npmFrom050(t)
		s.set("fail", "sudo npm uninstall*")
		wantCode(t, s.run(cfg, "update", "ai"), 1) // leaves both
		s.clear("fail")
		s.clear("log")
		wantCode(t, s.run(cfg, "remove", "ai"), 0)
		s.wantChanges(fromHome, npmOwnerCheck(), npmUninstallOld())
		wantCode(t, s.sh("ai-cli"), 127)
	})
	t.Run("not there", func(t *testing.T) {
		s, cfg := npmFrom050(t)
		r := s.run(cfg, "remove", "plain")
		wantCode(t, r, 1) // npm itself would say 0
		mustContain(t, r, "failed to remove plain", "isn't installed")
	})
}
