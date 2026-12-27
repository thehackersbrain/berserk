package cmd

import (
	"os"
	"strings"
	"testing"
)

const gemBin = "/.local/share/gem/ruby/3.4.0/bin"

func TestDoctorAddsMissingFoldersToPATH(t *testing.T) {
	export := func(dir string) string { return `export PATH="` + dir + `:$PATH"` }
	fish := func(dir string) string { return "fish_add_path " + dir }
	for shell, tc := range map[string]struct {
		rc   string
		line func(string) string
	}{
		"/bin/bash":     {".bashrc", export},
		"/usr/bin/zsh":  {".zshrc", export},
		"/usr/bin/fish": {".config/fish/config.fish", fish},
		"/bin/mksh":     {".kshrc", export},
		"/bin/other":    {".profile", export},
		"":              {".profile", export},
	} {
		t.Run(shell, func(t *testing.T) {
			s := newFakeOS(t)
			s.vars = []string{"SHELL=" + shell}
			s.set("home/"+tc.rc, "# mine")
			cfg := catalog(t, nil)

			r := s.run(cfg, "doctor")
			wantCode(t, r, 0)
			mustContain(t, r, "All backends available", "reload with: source "+s.home+"/"+tc.rc)
			// The others are on the fake system's PATH already.
			want := "# mine\n" +
				"\n# added by berserk doctor\n" + tc.line(s.home+gemBin) + "\n" +
				"\n# added by berserk doctor\n" + tc.line(optDir+"/bin") + "\n"
			if got := s.read("home/" + tc.rc); got != want {
				t.Errorf("%s has:\n%s\nwant:\n%s", tc.rc, got, want)
			}

			// The shell hasn't reloaded it yet, so PATH still lacks them.
			wantCode(t, s.run(cfg, "doctor"), 0)
			if got := s.read("home/" + tc.rc); got != want {
				t.Errorf("a second run changed %s:\n%s", tc.rc, got)
			}
			for _, other := range []string{".bashrc", ".zshrc", ".profile", ".kshrc", ".config/fish/config.fish"} {
				if other != tc.rc && s.exists("home/"+other) {
					t.Errorf("%s was written too", other)
				}
			}
		})
	}
}

func TestDoctorLeavesAGoodPATHAlone(t *testing.T) {
	s := newFakeOS(t)
	path := ""
	for _, v := range s.env() {
		if p, ok := strings.CutPrefix(v, "PATH="); ok {
			path = p
		}
	}
	s.vars = []string{"SHELL=/bin/zsh", "PATH=" + path + ":" + s.home + gemBin + "/:" + optDir + "/bin"}
	r := s.run(catalog(t, nil), "doctor")
	wantCode(t, r, 0)
	mustNotContain(t, r, "is not in PATH")
	if s.exists("home/.zshrc") {
		t.Errorf("wrote .zshrc:\n%s", s.read("home/.zshrc"))
	}
}

// berserk installs npm tools with --prefix ~/.local, whatever npm's own is.
func TestDoctorChecksWhereNpmToolsGo(t *testing.T) {
	r := bk(t, catalog(t, nil), "doctor")
	mustContain(t, r, "npm bin dir "+r.home+"/.local/bin")
}

func TestDoctorSetsUpWhatsMissing(t *testing.T) {
	s := newFakeOS(t)
	if err := os.Remove(optDir); err != nil {
		t.Fatal(err)
	}
	s.set("repo-packages", "cargo-update")
	wantCode(t, s.run(catalog(t, nil), "doctor", "-y"), 0)
	if fi, err := os.Stat(optDir + "/bin"); err != nil || !fi.IsDir() {
		t.Errorf("%s/bin wasn't created: %v", optDir, err)
	}
	log := strings.Join(s.changes(), "\n")
	for _, want := range []string{"pipx upgrade-shared", "sudo pacman -S --needed --noconfirm cargo-update"} {
		if !strings.Contains(log, want) {
			t.Errorf("didn't run %q:\n%s", want, log)
		}
	}
	s.clear("log")

	wantCode(t, s.run(catalog(t, nil), "doctor"), 0)
	log = strings.Join(s.changes(), "\n")
	if strings.Contains(log, "cargo-update") || strings.Contains(log, "sudo") {
		t.Errorf("set up again:\n%s", log)
	}
}

func TestDoctorReportsBrokenBackends(t *testing.T) {
	s := newFakeOS(t)
	s.clear("fakes/pipx")
	s.set("fail", "gem --version")
	r := s.run(catalog(t, nil), "doctor")
	wantCode(t, r, 0)
	mustContain(t, r, "pipx   not found in PATH", "gem    found at", "but failed to run", "2/6 backends missing")
	mustNotContain(t, r, "All backends available")
}

func TestPathAlreadyExports(t *testing.T) {
	const dir = "/home/me/.cargo/bin"
	for rc, want := range map[string]bool{
		"": false,
		`export PATH="/home/me/.cargo/bin:$PATH"`:         true,
		`export PATH="$PATH:/home/me/.cargo/bin"`:         true,
		"fish_add_path /home/me/.cargo/bin":               true,
		"PATH='/home/me/.cargo/bin'":                      true,
		"# export PATH=/home/me/.cargo/bin":               false,
		`export PATH="/home/me/.cargo/bin-old:$P"`:        false,
		`export PATH="/home/me/.cargo/bin/x:$P"`:          false,
		`P="/home/me/.cargo/bin-old:/home/me/.cargo/bin"`: true,
	} {
		if got := pathAlreadyExports(rc, dir); got != want {
			t.Errorf("%q: %v, want %v", rc, got, want)
		}
	}
}
