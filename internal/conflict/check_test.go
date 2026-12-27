package conflict

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

// fakeManagers makes PATH a folder with only these commands. Each prints its
// text, whatever it's asked.
func fakeManagers(t *testing.T, output map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range output {
		// `read` and `echo` are built into sh: nothing else is on PATH.
		script := "#!/bin/sh\nwhile IFS= read -r l; do echo \"$l\"; done <<'END'\n" + text + "\nEND\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

func TestLoadInstalled(t *testing.T) {
	fakeManagers(t, map[string]string{
		"pipx": "certipy-ad 5.0.4\nimpacket 0.13.0",
		"cargo": `cargo-update v18.0.0:
    cargo-install-update
    cargo-install-update-config
ripgrep v15.1.0 (https://github.com/BurntSushi/ripgrep#0a1b2c3d):
    rg
impacket v0.1.0:
    impacket`,
		"gem": "\n*** LOCAL GEMS ***\n\nbenchmark (default: 0.4.0)\nwpscan (3.8.28, 3.8.27)",
	})
	want := Snapshot{
		"certipy-ad":   "pipx",
		"impacket":     "pipx", // the first manager wins
		"cargo-update": "cargo",
		"ripgrep":      "cargo",
		"benchmark":    "gem",
		"wpscan":       "gem",
	}
	got := LoadInstalled()
	if !maps.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	if got.Check("impacket") != "pipx" || got.Check("rg") != "" {
		t.Errorf("Check: impacket %q, rg %q", got.Check("impacket"), got.Check("rg"))
	}
}

func TestLoadInstalledWithoutTheManagers(t *testing.T) {
	fakeManagers(t, nil)
	if got := LoadInstalled(); len(got) != 0 {
		t.Errorf("nothing is installed, got %v", got)
	}
	fakeManagers(t, map[string]string{"pipx": "", "cargo": "", "gem": "wpscan (3.8.28)"})
	if got := LoadInstalled(); !maps.Equal(got, Snapshot{"wpscan": "gem"}) {
		t.Errorf("got %v", got)
	}
	var none Snapshot
	if none.Check("x") != "" {
		t.Error("a nil snapshot knows about x")
	}
}
