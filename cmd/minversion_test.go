package cmd

import (
	"strings"
	"testing"
)

// tooNew needs a berserk that doesn't exist yet, and has an installer that this
// one doesn't know: the reason to ask for a newer one.
var tooNew = map[string]*string{
	"catalog.yaml":        ptr("min_berserk: 99.0.0\n"),
	"packages/tools.yaml": ptr("tools:\n  - {name: scan, installer: telepathy}\n"),
}

func TestCatalogNeedsANewerBerserk(t *testing.T) {
	for _, line := range []string{
		"install scan", "remove scan", "update scan", "update --tools", "update --backend pipx",
		"list", "search scan", "search info scan",
	} {
		t.Run(line, func(t *testing.T) {
			s := newFakeOS(t)
			r := s.run(catalog(t, tooNew), strings.Fields(line)...)
			wantCode(t, r, 1)
			mustContain(t, r, "needs berserk 99.0.0", "update berserk first: sudo pacman -Syu")
			mustNotContain(t, r, "telepathy", "berserk sync", "Usage:")
			s.wantChanges()
		})
	}
	t.Run("containers still work", func(t *testing.T) {
		wantCode(t, bk(t, catalog(t, tooNew), "list", "-d"), 0)
	})
	t.Run("this version is new enough", func(t *testing.T) {
		cfg := catalog(t, map[string]*string{"catalog.yaml": ptr("min_berserk: " + strings.TrimPrefix(Version, "v") + "\n")})
		wantCode(t, bk(t, cfg, "list"), 0)
	})
}

// The update is what brings a newer berserk, so the catalog can't hold it back.
func TestFullUpdateWithoutAUsableCatalog(t *testing.T) {
	missing := t.TempDir() + "/none"
	for name, tc := range map[string]struct {
		cfg  func(t *testing.T) string
		says string
	}{
		"too new": {func(t *testing.T) string { return catalog(t, tooNew) }, "run berserk update --tools"},
		"missing": {func(*testing.T) string { return missing }, "berserk sync"},
		"broken": {func(t *testing.T) string {
			return catalog(t, map[string]*string{"packages/tools.yaml": ptr("tools: [")})
		}, "parsing"},
		"broken config": {func(t *testing.T) string { return catalog(t, map[string]*string{"config.yaml": ptr("parallel: [")}) }, "config.yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newFakeOS(t)
			cfg := tc.cfg(t)
			r := s.run(cfg, "update", "-y")
			wantCode(t, r, 1) // the tools weren't updated
			mustContain(t, r, "tools weren't updated", tc.says)
			s.wantChanges("sudo pacman -Syu --noconfirm", "paru --version", "paru -Qua")

			r = s.run(cfg, "update", "--dry-run")
			mustContain(t, r, "would run: sudo pacman -Syu", tc.says)
			s.wantChanges()

			// Without the system, there's nothing left it could do.
			wantCode(t, s.run(cfg, "update", "--tools"), 1)
			s.wantChanges()

			s.set("fail", "sudo pacman*")
			wantCode(t, s.run(cfg, "update", "-y"), 1)
			s.wantChanges("sudo pacman -Syu --noconfirm")
		})
	}
}
