package cmd

// A catalog entry can name the commands it installs in `bins`. "Installed" then
// means they're really there.

import (
	"os"
	"strings"
	"testing"
)

func TestBinsAreChecked(t *testing.T) {
	bins := map[string]string{ // per case in backendCases
		"pipx from a repo":                     "webtool",
		"pipx from PyPI with a Python version": "oldtool",
		"cargo":                                "scan",
		"go from a repo":                       "probe",
		"go from a package path":               "fuzz",
		"gem with another package name":        "wpscan",
		"npm":                                  "ai-cli",
		"binary":                               "scanner",
		"git with Python scripts":              "roast, dump",
		"system with another package name":     "exiftool",
	}
	for name, b := range backendCases() {
		if b.tool == "own" {
			continue // custom, below
		}
		t.Run(name, func(t *testing.T) {
			want, ok := bins[name]
			if !ok {
				t.Fatal("no bins for this backend")
			}
			plain := b.yaml
			b.yaml = plain + ", bins: [" + want + "]"
			s, cfg := b.begin(t)
			for _, cmd := range []string{"install", "update"} {
				r := s.run(cfg, cmd, b.tool)
				wantCode(t, r, 0)
				mustContain(t, r, b.tool+" "+strings.TrimSuffix(cmd, "e")+"ed")
			}

			b.yaml = plain + ", bins: [" + want + ", ghost]"
			s, cfg = b.begin(t)
			r := s.run(cfg, "install", b.tool)
			wantCode(t, r, 1)
			mustContain(t, r, "ghost")
			mustNotContain(t, r, b.tool+" installed")
			if s.recorded(b.tool) {
				t.Error("recorded as installed")
			}
		})
	}
}

func TestBinsOfCustomTools(t *testing.T) {
	entry := func(step string) *string {
		return ptr("tools:\n  - {name: own, installer: custom, bins: [own-cli], steps: ['" + step + "']}\n")
	}
	const put = `mkdir -p ~/.local/bin; printf "#!/bin/sh\n" > ~/.local/bin/own-cli; `

	t.Run("there", func(t *testing.T) {
		s := newFakeOS(t)
		r := s.run(catalog(t, map[string]*string{"t.yaml": entry(put + "chmod +x ~/.local/bin/own-cli")}), "install", "own")
		wantCode(t, r, 0)
		mustNotContain(t, r, "PATH", "WARNING")
	})
	t.Run("missing", func(t *testing.T) {
		s := newFakeOS(t)
		r := s.run(catalog(t, map[string]*string{"t.yaml": entry("true")}), "install", "own")
		wantCode(t, r, 1)
		mustContain(t, r, "own-cli")
		if s.recorded("own") {
			t.Error("recorded as installed")
		}
	})
	t.Run("not executable", func(t *testing.T) {
		s := newFakeOS(t)
		wantCode(t, s.run(catalog(t, map[string]*string{"t.yaml": entry(put)}), "install", "own"), 1)
	})
	t.Run("another copy", func(t *testing.T) {
		s := newFakeOS(t)
		wantCode(t, s.sh("printf '#!/bin/sh\n' > $FAKE/usr/bin/own-cli; chmod +x $FAKE/usr/bin/own-cli"), 0)
		r := s.run(catalog(t, map[string]*string{"t.yaml": entry(put + "chmod +x ~/.local/bin/own-cli")}), "install", "own")
		wantCode(t, r, 0)
		mustContain(t, r, "WARNING", s.path("usr/bin/own-cli"), s.home+"/.local/bin/own-cli")
	})
}

func TestBinsTheShellWontFind(t *testing.T) {
	const tool = "tools:\n  - {name: ligolo, installer: go, repo: o/proxy, bins: [proxy]}\n  - {name: wp, installer: gem, package: wpscan, bins: [wpscan]}\n"
	cfg := func(t *testing.T) string { return catalog(t, map[string]*string{"t.yaml": ptr(tool)}) }

	t.Run("an older copy comes first", func(t *testing.T) {
		s := newFakeOS(t)
		wantCode(t, s.sh("printf '#!/bin/sh\n' > $FAKE/usr/bin/proxy; chmod +x $FAKE/usr/bin/proxy"), 0)
		c := cfg(t)
		for _, cmd := range []string{"install", "update"} {
			r := s.run(c, cmd, "ligolo")
			wantCode(t, r, 0) // it is installed
			mustContain(t, r, "WARNING", s.path("usr/bin/proxy"), s.home+"/go/bin/proxy")
		}
		if !s.recorded("ligolo") {
			t.Error("not recorded")
		}
	})
	t.Run("a link to the same file is fine", func(t *testing.T) {
		s := newFakeOS(t)
		if err := os.Symlink(s.home+"/go/bin/proxy", s.path("usr/bin/proxy")); err != nil {
			t.Fatal(err)
		}
		mustNotContain(t, s.run(cfg(t), "install", "ligolo"), "WARNING")
	})
	t.Run("the folder isn't in PATH", func(t *testing.T) {
		s := newFakeOS(t)
		r := s.run(cfg(t), "install", "wp")
		wantCode(t, r, 0)
		mustContain(t, r, "WARNING", s.home+"/.local/share/gem/ruby/3.4.0/bin", "isn't in your PATH", "berserk doctor")
	})
	t.Run("go puts them somewhere else", func(t *testing.T) {
		s := newFakeOS(t)
		s.vars = append(s.vars, "GOBIN="+s.home+"/gobin")
		r := s.run(cfg(t), "install", "ligolo")
		wantCode(t, r, 0)
		mustContain(t, r, s.home+"/gobin", "isn't in your PATH")
	})
}

func TestDryRunSkipsTheBinsCheck(t *testing.T) {
	s := newFakeOS(t)
	c := catalog(t, map[string]*string{"t.yaml": ptr("tools:\n  - {name: scan, installer: cargo, bins: [ghost]}\n")})
	wantCode(t, s.run(c, "install", "--dry-run", "scan"), 0)
	c2 := catalog(t, map[string]*string{"t.yaml": ptr("tools:\n  - {name: scan, installer: cargo}\n")})
	wantCode(t, s.run(c2, "install", "scan"), 0)
	wantCode(t, s.run(c, "update", "--dry-run", "scan"), 0)
}
