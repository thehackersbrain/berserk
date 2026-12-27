package cmd

// The full update installs binaries and custom tools again only when upstream
// has something new.

import (
	"net/http"
	"strings"
	"testing"
)

const upstreamTools = `tools:
  - {name: scanner, installer: binary, repo: o/scanner}
  - {name: rel, installer: custom, repo: o/rel, steps: ['echo run >> ~/rel']}
  - {name: tagged, installer: custom, repo: o/tagged, steps: ['echo run >> ~/tagged']}
  - {name: branchy, installer: custom, repo: o/branchy, branch: main, steps: ['echo run >> ~/branchy']}
  - {name: loose, installer: custom, steps: ['echo run >> ~/loose']}
  - {name: absent, installer: custom, repo: o/absent, steps: ['echo run >> ~/absent']}
`

func upstreamSystem(t *testing.T) (*fakeOS, string) {
	t.Helper()
	s := newFakeOS(t)
	github.release("o/scanner", asset{"scanner", program("1.0.0")})
	github.release("o/rel")
	github.noReleases("o/tagged")
	s.set("tags", "https://github.com/o/tagged v0.9", "https://github.com/o/tagged v0.10", "https://github.com/o/tagged v0.11-rc1",
		"https://github.com/o/tagged nightly", "https://github.com/o/other v9.0")
	cfg := catalog(t, map[string]*string{
		"packages/tools.yaml": ptr(upstreamTools),
		"config.yaml":         ptr("parallel: true\ninstall_dir: " + s.path("usr/bin") + "\n"),
	})
	wantCode(t, s.sh("cargo install cargo-update"), 0)
	wantCode(t, s.run(cfg, "install", "scanner", "rel", "tagged", "branchy", "loose"), 0)
	return s, cfg
}

func (s *fakeOS) runs(tool string) int { return strings.Count(s.read("home/"+tool), "run") }

func TestFullUpdateChecksUpstream(t *testing.T) {
	s, cfg := upstreamSystem(t)
	if v := s.entry("tagged").Version; v != "v0.10" {
		t.Errorf("tagged: recorded %q, want the newest finished version", v)
	}
	if v := s.entry("rel").Version; v != "v1.0.0" {
		t.Errorf("rel: recorded %q", v)
	}
	if c := s.entry("branchy").Commit; c != commit("1.0.0") {
		t.Errorf("branchy: recorded commit %q", c)
	}

	// Nothing new.
	asked := len(github.asked())
	r := s.run(cfg, "update", "--tools")
	wantCode(t, r, 0)
	for _, req := range github.asked()[asked:] {
		if !strings.HasPrefix(req, "/web/") { // the API allows 60 an hour
			t.Errorf("asked for %s", req)
		}
	}
	for _, tool := range []string{"rel", "tagged", "branchy", "loose"} {
		if n := s.runs(tool); n != 1 {
			t.Errorf("%s: installed %d times", tool, n)
		}
	}
	// berserk can't tell for this one, and says so.
	mustContain(t, r, "loose", "berserk update loose")

	// All have something new.
	github.release("o/scanner", asset{"scanner", program("2.0.0")})
	github.tag("o/scanner", "v2.0.0")
	github.tag("o/rel", "v2.0.0")
	s.set("tags", "https://github.com/o/tagged v0.11")
	s.set("latest", "https://github.com/o/branchy 2.0.0")
	for range 2 { // the second time there's nothing left to do
		r = s.run(cfg, "update", "--tools")
		wantCode(t, r, 0)
	}
	mustContain(t, s.sh("scanner"), "2.0.0")
	for tool, want := range map[string]int{"rel": 2, "tagged": 2, "branchy": 2, "loose": 1, "absent": 0} {
		if n := s.runs(tool); n != want {
			t.Errorf("%s: installed %d times, want %d", tool, n, want)
		}
	}
	if s.entry("scanner").Version != "v2.0.0" || s.entry("tagged").Version != "v0.11" || s.entry("branchy").Commit != commit("2.0.0") {
		t.Errorf("state:\n%s", s.state())
	}
}

func TestFullUpdateUpstreamProblems(t *testing.T) {
	t.Run("upstream can't be reached", func(t *testing.T) {
		s, cfg := upstreamSystem(t)
		github.answer("/web/o/scanner", http.StatusBadGateway)
		github.tag("o/rel", "v2.0.0")
		r := s.run(cfg, "update", "--tools")
		wantCode(t, r, 1)
		mustContain(t, r, "scanner", "1 update(s) failed")
		if s.runs("rel") != 2 {
			t.Error("one failure stopped the others")
		}
	})
	t.Run("a failing update is tried again", func(t *testing.T) {
		s, cfg := upstreamSystem(t)
		github.tag("o/scanner", "v2.0.0")
		github.answer("/download/", http.StatusBadGateway)
		wantCode(t, s.run(cfg, "update", "--tools"), 1)
		if v := s.entry("scanner").Version; v != "v1.0.0" {
			t.Errorf("recorded %q although it failed", v)
		}
	})
	t.Run("a deleted binary comes back", func(t *testing.T) {
		s, cfg := upstreamSystem(t)
		s.clear("usr/bin/scanner")
		wantCode(t, s.run(cfg, "update", "--tools"), 0)
		mustContain(t, s.sh("scanner"), "1.0.0")
	})
	t.Run("--backend", func(t *testing.T) {
		s, cfg := upstreamSystem(t)
		github.release("o/scanner", asset{"scanner", program("2.0.0")})
		github.tag("o/scanner", "v2.0.0")
		github.tag("o/rel", "v2.0.0")
		r := s.run(cfg, "update", "--backend", "binary")
		wantCode(t, r, 0)
		mustNotContain(t, r, "loose")
		mustContain(t, s.sh("scanner"), "2.0.0")
		if s.runs("rel") != 1 {
			t.Error("updated a custom tool")
		}
		wantCode(t, s.run(cfg, "update", "--backend", "custom"), 0)
		if s.runs("rel") != 2 {
			t.Error("didn't update the custom tool")
		}
	})
	t.Run("--dry-run", func(t *testing.T) {
		s, cfg := upstreamSystem(t)
		github.tag("o/scanner", "v2.0.0")
		r := s.run(cfg, "update", "--tools", "--dry-run")
		wantCode(t, r, 0)
		mustContain(t, r, "would update scanner: v1.0.0 -> v2.0.0", "loose")
		mustNotContain(t, r, "would update rel")
	})
	t.Run("a tool that left the catalog is mentioned", func(t *testing.T) {
		s, _ := upstreamSystem(t)
		cfg := catalog(t, map[string]*string{"packages/tools.yaml": ptr("tools:\n  - {name: x, installer: cargo}\n")})
		r := s.run(cfg, "update", "--tools")
		wantCode(t, r, 0)
		mustContain(t, r, "Not in the catalog any more", "scanner")
	})
}

func TestGitHubRateLimit(t *testing.T) {
	s := newFakeOS(t)
	github.release("o/scanner", asset{"scanner", program("1.0.0")})
	github.answer("/repos/", http.StatusForbidden)
	cfg := binaryCatalog(t, s)
	r := s.run(cfg, "install", "scanner")
	wantCode(t, r, 1)
	mustContain(t, r, "60 requests an hour", "github_token")
	github.reset()
	github.answer("/repos/", http.StatusBadGateway)
	mustNotContain(t, s.run(cfg, "install", "scanner"), "github_token")
}
