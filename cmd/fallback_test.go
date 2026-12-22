package cmd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thehackersbrain/berserk/internal/aur"
	"github.com/thehackersbrain/berserk/internal/registry"
)

// fakeSystem puts a pacman that only knows "inrepo" and a working paru on
// PATH, and an AUR that only knows "inaur".
func fakeSystem(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script("pacman", `for a; do last=$a; done
[ "$last" = inrepo ] && exit 0
echo "error: target not found: $last" >&2; exit 1`)
	script("paru", "exit 0")
	t.Setenv("PATH", dir+":/usr/bin:/bin")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := `{"results":[]}`
		if strings.Contains(r.URL.RawQuery, "inaur") {
			body = `{"results":[{"Name":"inaur","Version":"1-1"}]}`
		}
		w.Write([]byte(body)) //nolint:errcheck
	}))
	oldRPC, oldIn, oldTTY, oldRoot := aur.RPC, promptIn, isInteractive, runningAsRoot
	aur.RPC = srv.URL
	isInteractive = func() bool { return true }
	runningAsRoot = func() bool { return false }
	t.Cleanup(func() {
		srv.Close()
		aur.RPC, promptIn, isInteractive, runningAsRoot = oldRPC, oldIn, oldTTY, oldRoot
	})
}

func TestResolveOrder(t *testing.T) {
	fakeSystem(t)
	reg := &registry.Registry{Tools: []registry.Tool{{Name: "incatalog", Installer: "go"}}}

	items, err := resolveInstallArgs([]string{"incatalog", "inrepo", "inaur"}, reg, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || items[0].fallback || items[1].tool.Installer != "system" || items[1].aur != nil || items[2].aur == nil {
		t.Errorf("unexpected items: %+v", items)
	}
	for _, args := range [][]string{{"inrepo", "nowhere"}, {"--overwrite"}, {"-Rns"}, {"a b"}, {"../x"}} {
		if _, err := resolveInstallArgs(args, reg, false); err == nil {
			t.Errorf("%v: want an error", args)
		}
	}
	if _, err := resolveInstallArgs([]string{"inaur"}, reg, true); err == nil {
		t.Error("--no-aur still used the AUR")
	}
}

func TestConfirmAUR(t *testing.T) {
	item := []installItem{{tool: registry.Tool{Name: "inaur"}, fallback: true, aur: &aur.Package{Name: "inaur"}}}
	for in, want := range map[string]int{"y\n": 1, "n\n": 0, "\n": 0, "": 0} {
		fakeSystem(t)
		promptIn = strings.NewReader(in)
		got, err := confirmAURItems(item, false)
		if err != nil || len(got) != want {
			t.Errorf("answer %q: %d items, err %v; want %d", in, len(got), err, want)
		}
	}

	fakeSystem(t)
	promptIn = strings.NewReader("y\n")
	isInteractive = func() bool { return false }
	if _, err := confirmAURItems(item, false); err == nil {
		t.Error("installed from the AUR without a terminal to ask on")
	}
	isInteractive = func() bool { return true }
	runningAsRoot = func() bool { return true }
	if _, err := confirmAURItems(item, false); err == nil {
		t.Error("built an AUR package as root")
	}
}

func TestNewsSince(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	old := pacmanLog
	defer func() { pacmanLog = old }()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	pacmanLog = filepath.Join(t.TempDir(), "none")
	if got := newsSince(now); !got.Equal(now.AddDate(0, -1, 0)) {
		t.Errorf("no log: %v", got)
	}
	pacmanLog = filepath.Join(t.TempDir(), "pacman.log")
	log := "[2026-12-18T19:07:29+0530] [PACMAN] starting full system upgrade\n[2026-12-19T18:52:56+0530] [PACMAN] starting full system upgrade\n[2026-12-20T10:00:00+0530] [ALPM] installed foo (1-1)\n"
	if err := os.WriteFile(pacmanLog, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := newsSince(now).UTC().Format(time.RFC3339); got != "2026-12-19T13:22:56Z" {
		t.Errorf("from log: %s", got)
	}
	markNewsSeen(now)
	if got := newsSince(now.Add(time.Hour)); !got.Equal(now) {
		t.Errorf("after marking: %v", got)
	}
}
