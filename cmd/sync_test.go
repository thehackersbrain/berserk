package cmd

// The catalog in berserk's own place, /usr/share/berserk, which the other tests
// replace with --config.

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const catalogURL = "https://github.com/berserkarch/berserk-repo.git"

type syncOS struct {
	*fakeOS
	dir string
}

// publish changes what the catalog's repo has.
func (s syncOS) publish(version string, files map[string]string) {
	s.t.Helper()
	for name, body := range files {
		s.clear("upstream/berserk-repo/" + name)
		s.set("upstream/berserk-repo/"+name, body)
	}
	s.set("latest", catalogURL+" "+version)
}

// bk runs berserk without --config.
func (s syncOS) bk(args ...string) result {
	s.t.Helper()
	return s.exec(bkBin, args...)
}

func (s syncOS) pulled() bool { return strings.Contains(s.read("log"), "pull --ff-only") }

func newSyncOS(t *testing.T) syncOS {
	t.Helper()
	s := syncOS{newFakeOS(t), filepath.Join(optDir, ".catalog")}
	s.publish("1.0.0", map[string]string{
		"config.yaml": "parallel: true\ninstall_dir: " + s.path("usr/bin"),
		"tools.yaml":  "tools:\n  - {name: scan, installer: cargo}",
	})
	wantCode(t, s.sh("cargo install cargo-update"), 0)
	wantCode(t, s.bk("sync"), 0)
	s.clear("log")
	return s
}

const withNew = "tools:\n  - {name: scan, installer: cargo}\n  - {name: fresh, installer: cargo}"

func TestSync(t *testing.T) {
	s := newSyncOS(t)
	pull := "sudo git -C " + s.dir + " pull --ff-only"

	r := s.bk("sync") // nothing new, so no password for it either
	wantCode(t, r, 0)
	mustContain(t, r, "up to date")
	s.wantChanges()

	s.publish("2.0.0", map[string]string{"tools.yaml": withNew})
	wantCode(t, s.bk("sync"), 0)
	s.wantChanges(pull)
	mustContain(t, s.bk("search", "fresh"), "fresh")

	s.set("fail", "git ls-remote*")
	wantCode(t, s.bk("sync"), 1)
}

func TestUpdateSyncsTheCatalog(t *testing.T) {
	t.Run("after the system, before the tools", func(t *testing.T) {
		s := newSyncOS(t)
		wantCode(t, s.bk("install", "scan"), 0)
		// The entry changes: the update has to use the new one.
		s.publish("2.0.0", map[string]string{"tools.yaml": "tools:\n  - {name: scan, installer: cargo, bins: [renamed]}\n  - {name: loose, installer: custom, steps: ['true']}"})
		s.clear("log")
		wantCode(t, s.bk("update", "-y"), 0)
		got := strings.Join(s.changes(), "\n")
		want := []string{"sudo pacman -Syu --noconfirm", "paru -Qua", "sudo git -C " + s.dir + " pull --ff-only", "cargo install-update -a"}
		at := 0
		for _, w := range want {
			i := strings.Index(got[at:], w)
			if i < 0 {
				t.Fatalf("missing, or in the wrong order: %s\n%s", w, got)
			}
			at += i
		}
		wantCode(t, s.bk("install", "loose"), 0)
	})
	t.Run("--tools", func(t *testing.T) {
		s := newSyncOS(t)
		s.publish("2.0.0", map[string]string{"tools.yaml": withNew})
		wantCode(t, s.bk("update", "--tools"), 0)
		mustContain(t, s.bk("search", "fresh"), "fresh")
	})
	t.Run("not when tools are named, on a dry run, or with --config", func(t *testing.T) {
		s := newSyncOS(t)
		wantCode(t, s.bk("install", "scan"), 0)
		copied := s.path("copied")
		wantCode(t, s.sh("cp -R "+s.dir+" "+copied), 0)
		s.publish("2.0.0", map[string]string{"tools.yaml": withNew})
		for _, line := range []string{"update scan", "update --backend cargo", "update --tools --dry-run", "update --tools --config " + copied} {
			wantCode(t, s.bk(strings.Fields(line)...), 0)
			if s.pulled() {
				t.Errorf("berserk %s pulled the catalog", line)
			}
		}
	})
	t.Run("a failed pull doesn't stop the tools", func(t *testing.T) {
		for _, fail := range []string{"sudo git*", "git ls-remote*berserk-repo.git HEAD"} {
			s := newSyncOS(t)
			wantCode(t, s.bk("install", "scan"), 0)
			s.publish("2.0.0", map[string]string{"tools.yaml": withNew})
			s.set("fail", fail)
			s.set("latest", "scan 2.0.0")
			r := s.bk("update", "--tools")
			wantCode(t, r, 0)
			mustContain(t, r, "catalog", "carrying on with the one that's there")
			mustContain(t, s.sh("scan"), "2.0.0")
		}
	})
	t.Run("a missing or broken catalog is fixed by it", func(t *testing.T) {
		s := newSyncOS(t)
		wantCode(t, s.bk("install", "scan"), 0)
		if err := os.RemoveAll(s.dir); err != nil {
			t.Fatal(err)
		}
		wantCode(t, s.bk("update", "--tools"), 0)

		s.publish("2.0.0", map[string]string{"tools.yaml": "tools: ["})
		wantCode(t, s.bk("sync"), 0)
		wantCode(t, s.bk("update", "--tools"), 1)
		s.publish("3.0.0", map[string]string{"tools.yaml": withNew})
		wantCode(t, s.bk("update", "--tools"), 0)
	})
}

// The rest of the update is for the berserk that pacman just installed: it's
// the one the new catalog is made for.
func TestUpdateGoesOnWithTheNewBerserk(t *testing.T) {
	setup := func(t *testing.T, script string) (syncOS, string) {
		t.Helper()
		s := newSyncOS(t)
		bin := s.path("usr/bin/berserk")
		if err := os.Link(bkBin, bin); err != nil {
			t.Fatal(err)
		}
		s.set("new-berserk", "#!/bin/bash\necho \"$*\" >>\"$FAKE/new-ran\"\n"+script)
		wantCode(t, s.sh(`chmod +x "$FAKE/new-berserk"`), 0)
		return s, bin
	}
	t.Run("same options", func(t *testing.T) {
		s, bin := setup(t, "exit 0")
		s.publish("2.0.0", map[string]string{"tools.yaml": withNew})
		wantCode(t, s.exec(bin, "update", "-y"), 0)
		if got := s.read("new-ran"); got != "update --tools --yes\n" {
			t.Errorf("ran it with %q", got)
		}
		// The AUR comes first; the catalog and the tools are the new one's.
		s.wantChanges("sudo pacman -Syu --noconfirm", "paru --version", "paru -Qua")
	})
	t.Run("--config", func(t *testing.T) {
		s, bin := setup(t, "exit 0")
		cfg := catalog(t, nil)
		wantCode(t, s.exec(bin, "--config", cfg, "update"), 0)
		if got := s.read("new-ran"); got != "update --tools --config "+cfg+"\n" {
			t.Errorf("ran it with %q", got)
		}
	})
	t.Run("its failure counts", func(t *testing.T) {
		s, bin := setup(t, "exit 1")
		wantCode(t, s.exec(bin, "update"), 1)
	})
	t.Run("an AUR failure still counts", func(t *testing.T) {
		s, bin := setup(t, "exit 0")
		s.set("fail", "paru -Qua")
		wantCode(t, s.exec(bin, "update"), 1)
		if !s.exists("new-ran") {
			t.Error("the tools weren't updated")
		}
	})
}

func TestUserConfig(t *testing.T) {
	const user = "home/.config/berserk/config.yaml"
	setup := func(t *testing.T) (syncOS, string) {
		s := newSyncOS(t)
		github.release("o/scanner", asset{"scanner", program("1.0.0")})
		s.publish("2.0.0", map[string]string{
			"config.yaml": "github_token: from-system\ninstall_dir: " + s.path("usr/bin"),
			"tools.yaml":  "tools:\n  - {name: scanner, installer: binary, repo: o/scanner}",
		})
		wantCode(t, s.bk("sync"), 0)
		return s, s.path("home/bin")
	}

	t.Run("its keys win, the others stay", func(t *testing.T) {
		s, _ := setup(t)
		s.set(user, "install_dir: ~/bin")
		wantCode(t, s.bk("install", "scanner"), 0)
		if !s.exists("home/bin/scanner") {
			t.Error("not in the user's install_dir")
		}
		if got := github.tokens(); len(got) == 0 || got[0] != "Bearer from-system" {
			t.Errorf("tokens sent: %q", got)
		}
	})
	t.Run("the environment still wins", func(t *testing.T) {
		s, _ := setup(t)
		s.set(user, "github_token: from-user")
		wantCode(t, s.bk("install", "scanner"), 0)
		s.vars = append(s.vars, "GITHUB_TOKEN=from-env")
		wantCode(t, s.bk("update", "scanner"), 0)
		got := strings.Join(github.tokens(), " ")
		if !strings.HasPrefix(got, "Bearer from-user") || !strings.HasSuffix(got, "Bearer from-env") {
			t.Errorf("tokens sent: %q", got)
		}
	})
	t.Run("not with --config", func(t *testing.T) {
		s, _ := setup(t)
		s.set(user, "install_dir: ~/bin")
		wantCode(t, s.sh("cp -R "+s.dir+" ~/copied"), 0)
		wantCode(t, s.run(s.path("home/copied"), "install", "scanner"), 0)
		if !s.exists("usr/bin/scanner") {
			t.Error("the user's file changed a catalog given with --config")
		}
	})
	t.Run("broken", func(t *testing.T) {
		s, _ := setup(t)
		s.set(user, "parallel: [")
		r := s.bk("install", "scanner")
		wantCode(t, r, 1)
		mustContain(t, r, s.path(user))
		mustNotContain(t, r, "berserk sync")
	})
	t.Run("the rate limit points to it", func(t *testing.T) {
		s, _ := setup(t)
		s.set(user, "github_token: ''")
		github.answer("/repos/", http.StatusForbidden)
		mustContain(t, s.bk("install", "scanner"), "~/.config/berserk/config.yaml")
	})
	t.Run("an edited system file", func(t *testing.T) {
		s, _ := setup(t)
		if err := os.WriteFile(filepath.Join(s.dir, "config.yaml"), []byte("parallel: false\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		s.publish("3.0.0", map[string]string{"config.yaml": "parallel: true"})
		r := s.bk("sync")
		wantCode(t, r, 1)
		mustContain(t, r, "~/.config/berserk/config.yaml", "checkout -- config.yaml")
	})
}
