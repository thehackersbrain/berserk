package cmd

import (
	"os/exec"
	"strings"
	"testing"
)

// Without a terminal, a sudo that asks for the password counts as a failed
// login, and three of those lock the user out of sudo for ten minutes.
func TestNoFailedLoginsWithoutATerminal(t *testing.T) {
	for name, b := range backendCases() {
		if b.tool == "own" {
			continue // sudo in custom steps is up to the entry
		}
		t.Run(name, func(t *testing.T) {
			s, cfg := b.begin(t)
			for _, cmd := range []string{"install", "update", "remove"} {
				if cmd == "remove" && b.remove == nil {
					continue
				}
				s.clear("failed-logins")
				wantCode(t, s.run(cfg, cmd, "-y", b.tool), 0)
				if got := s.read("failed-logins"); got != "" {
					t.Errorf("%s: sudo asked for a password:\n%s", cmd, got)
				}
			}
		})
	}
	t.Run("full update", func(t *testing.T) {
		s, cfg := sweepSystem(t)
		s.clear("failed-logins")
		wantCode(t, s.run(cfg, "update", "-y"), 0)
		if got := s.read("failed-logins"); got != "" {
			t.Errorf("sudo asked for a password:\n%s", got)
		}
	})
	t.Run("moving an npm tool", func(t *testing.T) {
		s, cfg := npmFrom050(t)
		s.clear("failed-logins")
		wantCode(t, s.run(cfg, "update", "ai"), 0)
		s.wantMoved(true)
		if got := s.read("failed-logins"); got != "" {
			t.Errorf("sudo asked for a password:\n%s", got)
		}
	})
}

// In a terminal, berserk asks for the password before it starts, but only if
// something it's about to do needs root.
func TestSudoIsAskedOnlyWhenNeeded(t *testing.T) {
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("needs script, to run berserk in a terminal")
	}
	const tools = `tools:
  - {name: scan, installer: cargo}
  - {name: ai, installer: npm, package: "@o/ai-cli@latest"}
  - {name: probe, installer: go, repo: o/probe}
  - {name: withdeps, installer: cargo, depends: {arch: [openssl]}}
  - {name: exif, installer: system}
  - {name: plain, installer: custom, steps: ["true"]}
  - {name: rooted, installer: custom, steps: ["true", "sudo true"]}
`
	for _, tc := range []struct {
		args string
		asks bool
	}{
		{"install scan", false},
		{"install scan ai probe plain", false},
		{"update scan", false},
		{"update --tools", false},
		{"update --backend npm", false},
		{"install withdeps", true},
		{"install exif", true},
		{"install rooted", true},
		{"install scan rooted", true},
		{"install --dry-run exif", false},
	} {
		t.Run(tc.args, func(t *testing.T) {
			s := newFakeOS(t)
			s.set("repo-packages", "openssl", "exif")
			wantCode(t, s.sh("cargo install cargo-update"), 0)
			cfg := catalog(t, map[string]*string{"packages/tools.yaml": ptr(tools)})
			if tc.args == "update scan" {
				wantCode(t, s.run(cfg, "install", "scan"), 0)
			}
			s.clear("log")
			r := s.exec(script, "-qec", bkBin+" --config "+cfg+" "+tc.args+" -y", "/dev/null")
			wantCode(t, r, 0)
			if asked := strings.Contains(s.read("log"), "sudo -v"); asked != tc.asks {
				t.Errorf("asked for the password: %v, want %v", asked, tc.asks)
			}
		})
	}
	t.Run("old npm copies in /usr", func(t *testing.T) {
		for _, args := range []string{"update --tools", "update ai", "install ai"} {
			s, cfg := npmFrom050(t)
			s.set("fail", "cargo install-update*")
			s.exec(script, "-qec", bkBin+" --config "+cfg+" "+args, "/dev/null")
			if !strings.Contains(s.read("log"), "sudo -v") {
				t.Errorf("%s: didn't ask", args)
			}
			s.wantMoved(true)
		}
	})
}

// sudo forgets the password after a few minutes. The tests' berserk refreshes it
// every 100 ms instead of every 4 minutes.
func TestSudoStaysWarm(t *testing.T) {
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("needs script, from util-linux")
	}
	s := newFakeOS(t)
	s.set("repo-packages", "jq")
	cfg := catalog(t, map[string]*string{"packages/tools.yaml": ptr(`tools:
  - {name: long, installer: custom, steps: ['sleep 1'], depends: {arch: [jq]}}
  - {name: rootless, installer: custom, steps: ['sleep 0.5']}
`)})
	run := func(args string) int {
		s.clear("log")
		wantCode(t, s.exec(script, "-qec", bkBin+" --config "+cfg+" "+args, "/dev/null"), 0)
		return strings.Count(s.read("log"), "sudo -v")
	}
	if n := run("install -y long"); n < 4 {
		t.Errorf("sudo -v ran %d times", n)
	}
	if n := run("install -y rootless"); n != 0 {
		t.Errorf("sudo -v ran %d times for a tool that doesn't need root", n)
	}
	s.set("fail", "sudo -v")
	if n := run("install -y long"); n != 1 { // it asked once, and gave up
		t.Errorf("sudo -v ran %d times after failing", n)
	}
	s.clear("fail")
	if n := run("update -y --no-aur"); n < 1 { // so its password lasts to the tools
		t.Error("the full update didn't ask up front")
	}
}
