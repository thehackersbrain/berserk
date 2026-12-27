package cmd

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thehackersbrain/berserk/internal/installer"
)

func TestSelfUpdateDecision(t *testing.T) {
	dir := t.TempDir()
	// t.TempDir may itself sit behind a symlink.
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(dir, "berserk")
	link := filepath.Join(dir, "link")
	if err := os.WriteFile(real, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name                     string
		exe, pkg                 string
		ownerErr                 error
		interactive              bool
		input                    string
		wantUpdate, wantDownload bool
	}{
		{name: "owned, yes", exe: real, pkg: "berserk", interactive: true, input: "y\n", wantUpdate: true},
		{name: "owned, no", exe: real, pkg: "berserk", interactive: true, input: "n\n"},
		{name: "owned, enter", exe: real, pkg: "berserk", interactive: true, input: "\n"},
		{name: "owned, EOF", exe: real, pkg: "berserk", interactive: true},
		{name: "owned, no terminal", exe: real, pkg: "berserk", input: "y\n"},
		{name: "owned through a symlink", exe: link, pkg: "berserk", interactive: true, input: "yes\n", wantUpdate: true},
		{name: "not owned", exe: real, wantDownload: true},
		{name: "not owned, through a symlink", exe: link, wantDownload: true},
		{name: "ownership check fails", exe: real, ownerErr: errors.New("boom"), interactive: true, input: "y\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var updated bool
			var downloaded string
			err := selfUpdater{
				owner: func(path string) (string, error) {
					if path != real {
						t.Errorf("ownership checked on %s, want %s", path, real)
					}
					return tc.pkg, tc.ownerErr
				},
				interactive: tc.interactive,
				in:          strings.NewReader(tc.input),
				sysUpdate:   func() error { updated = true; return nil },
				download:    func(exe string) error { downloaded = exe; return nil },
			}.run(tc.exe)

			if !errors.Is(err, tc.ownerErr) {
				t.Errorf("err = %v, want %v", err, tc.ownerErr)
			}
			if updated != tc.wantUpdate {
				t.Errorf("pacman -Syu ran: %v, want %v", updated, tc.wantUpdate)
			}
			want := ""
			if tc.wantDownload {
				want = real
			}
			if downloaded != want {
				t.Errorf("downloaded to %q, want %q", downloaded, want)
			}
		})
	}
}

// fakePacman puts a pacman on PATH that runs the given shell script.
func fakePacman(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pacman"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPacmanOwner(t *testing.T) {
	cases := []struct {
		name, script, want string
		wantErr            bool
	}{
		{"owned", `echo berserk`, "berserk", false},
		{"not owned", `echo "error: No package owns $3" >&2; exit 1`, "", false},
		{"pacman fails", `echo "error: failed to initialize alpm library" >&2; exit 1`, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PATH", fakePacman(t, tc.script))
			got, err := installer.PacmanOwner("/usr/bin/berserk")
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Errorf("got %q, %v; want %q, error %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
	t.Run("no pacman", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if got, err := installer.PacmanOwner("/usr/bin/berserk"); got != "" || err != nil {
			t.Errorf("got %q, %v; want unowned", got, err)
		}
	})
}

// The packaged case end to end, without a terminal: --yes must not run
// anything, and no catalog is needed.
func TestSelfUpdateOwnedPrintsCommand(t *testing.T) {
	path := fakePacman(t, `case "$1" in -Qqo) echo berserk;; *) echo "UNEXPECTED $*"; exit 1;; esac`)
	c := exec.Command(bkBin, "--config", t.TempDir(), "self-update", "--yes")
	c.Env = []string{"PATH=" + path, "HOME=" + t.TempDir(), "NO_COLOR=1", "TERM=dumb"}
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	s := string(out)
	if !strings.Contains(s, "sudo pacman -Syu") || strings.Contains(s, "Downloading") ||
		strings.Contains(s, "UNEXPECTED") || strings.Contains(s, "[y/N]") {
		t.Errorf("unexpected output:\n%s", s)
	}
}
