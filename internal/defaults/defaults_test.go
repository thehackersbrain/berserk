package defaults

import (
	"os"
	"path/filepath"
	"testing"
)

const (
	v1     = "[Appearance]\nstyle=Fusion\n\n[SettingsWindow]\ngeometry=1\n"
	v1Used = "[Appearance]\nstyle=Fusion\n\n[SettingsWindow]\ngeometry=999\n"
	v2     = "[Appearance]\nstyle=kvantum\n"
	edited = "[Appearance]\nstyle=mine\n"
)

type env struct {
	t                          *testing.T
	home, skel, target, record string
	files                      []File
}

func newEnv(t *testing.T) env {
	dir := t.TempDir()
	e := env{t: t, home: filepath.Join(dir, "home"), skel: filepath.Join(dir, "skel.conf"), record: filepath.Join(dir, "state", "d.yaml")}
	e.target = filepath.Join(e.home, "qt.conf")
	e.files = []File{{"qt.conf", []string{filepath.Join(dir, "missing"), e.skel}}}
	return e
}

func (e env) write(path, s string) {
	e.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e env) refresh(want int, content string) {
	e.t.Helper()
	got, err := Refresh(e.files, e.home, e.record)
	if err != nil {
		e.t.Fatal(err)
	}
	if len(got) != want {
		e.t.Fatalf("updated %v, want %d file(s)", got, want)
	}
	if b, _ := os.ReadFile(e.target); string(b) != content {
		e.t.Fatalf("file is %q, want %q", b, content)
	}
}

func TestUneditedFollowsTheDefault(t *testing.T) {
	e := newEnv(t)
	e.write(e.skel, v1)
	e.write(e.target, v1)
	e.refresh(0, v1)
	e.write(e.target, v1Used) // qt6ct saved its window position: not an edit
	e.write(e.skel, v2)
	e.refresh(1, v2)
	e.refresh(0, v2)
	if info, _ := os.Stat(e.target); info.Mode().Perm() != 0o600 {
		t.Errorf("mode changed to %v", info.Mode())
	}
}

func TestEditedIsLeftAlone(t *testing.T) {
	e := newEnv(t)
	e.write(e.skel, v1)
	e.write(e.target, v1)
	e.refresh(0, v1)
	e.write(e.target, edited)
	e.write(e.skel, v2)
	e.refresh(0, edited)
}

func TestNeverSeenAsDefaultIsLeftAlone(t *testing.T) {
	e := newEnv(t)
	e.write(e.skel, v2)
	e.write(e.target, v1)
	e.refresh(0, v1)
}

func TestMissingFileIsNotCreated(t *testing.T) {
	e := newEnv(t)
	e.write(e.skel, v1)
	e.refresh(0, "")
	if _, err := os.Stat(e.target); err == nil {
		t.Error("created a file the user doesn't have")
	}
}

func TestSymlinkIsLeftAlone(t *testing.T) {
	e := newEnv(t)
	e.write(e.skel, v1)
	real := filepath.Join(e.home, "dotfiles.conf")
	e.write(real, v1)
	if err := os.Symlink(real, e.target); err != nil {
		t.Fatal(err)
	}
	e.refresh(0, v1)
	e.write(e.skel, v2)
	e.refresh(0, v1)
}
