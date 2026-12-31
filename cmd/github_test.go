package cmd

// A fake GitHub for the binary installer. One server runs for the whole test
// binary, because its address is linked into berserk; every fake system starts
// with an empty one.

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
)

type asset struct {
	name string
	body string
}

type fakeGitHub struct {
	url string

	mu       sync.Mutex
	releases map[string][]asset // latest release by owner/name
	tags     map[string]string  // its tag, v1.0.0 unless set
	bare     map[string]bool    // repos without releases
	pages    map[string]string  // other files, by path
	status   map[string]int     // forced status by path prefix
	redirect map[string]string  // where a path leads to
	requests []string           // "<path> <Authorization header>"
}

var github = &fakeGitHub{}

func (g *fakeGitHub) start() (stop func()) {
	srv := httptest.NewServer(g)
	g.url = srv.URL
	g.reset()
	return srv.Close
}

func (g *fakeGitHub) reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.releases, g.pages, g.status, g.requests = map[string][]asset{}, map[string]string{}, map[string]int{}, nil
	g.redirect = map[string]string{}
	g.tags, g.bare = map[string]string{}, map[string]bool{}
}

// release makes assets the latest release of repo.
func (g *fakeGitHub) release(repo string, assets ...asset) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.releases[repo] = assets
}

// tag names the latest release of repo.
func (g *fakeGitHub) tag(repo, tag string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tags[repo] = tag
}

func (g *fakeGitHub) tagOf(repo string) string {
	if tag := g.tags[repo]; tag != "" {
		return tag
	}
	return "v1.0.0"
}

// noReleases makes repo one that exists, without releases.
func (g *fakeGitHub) noReleases(repo string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.bare[repo] = true
}

// page serves body at path, and returns its address.
func (g *fakeGitHub) page(path, body string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pages[path] = body
	return g.url + path
}

// answer makes every path starting with prefix answer with an HTTP status.
func (g *fakeGitHub) answer(prefix string, status int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.status[prefix] = status
}

// moved makes path a redirect to another address.
func (g *fakeGitHub) moved(path, to string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.redirect[path] = to
}

// asked returns the requests so far.
func (g *fakeGitHub) asked() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.requests)
}

func (g *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = append(g.requests, strings.TrimSpace(r.URL.Path+" "+r.Header.Get("Authorization")))
	for prefix, status := range g.status {
		if strings.HasPrefix(r.URL.Path, prefix) {
			if status == http.StatusForbidden { // what GitHub answers over the limit
				w.Header().Set("X-RateLimit-Remaining", "0")
			}
			http.Error(w, `{"message": "made to fail"}`, status)
			return
		}
	}
	if to := g.redirect[r.URL.Path]; to != "" {
		http.Redirect(w, r, to, http.StatusFound)
		return
	}
	// The website, as opposed to the API: a redirect to the latest release, or
	// to the empty list of them.
	if repo, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/web/"), "/releases/latest"); ok && strings.HasPrefix(r.URL.Path, "/web/") {
		to := g.url + "/web/" + repo + "/releases"
		if _, known := g.releases[repo]; known {
			to += "/tag/" + g.tagOf(repo)
		} else if !g.bare[repo] {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, to, http.StatusFound)
		return
	}

	if repo, ok := strings.CutPrefix(r.URL.Path, "/repos/"); ok {
		repo, ok = strings.CutSuffix(repo, "/releases/latest")
		assets, known := g.releases[repo]
		if !ok || !known {
			// Real GitHub answers the same for no such repo and no releases.
			http.NotFound(w, r)
			return
		}
		type wire struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		}
		var release struct {
			Tag    string `json:"tag_name"`
			Assets []wire `json:"assets"`
		}
		release.Tag = g.tagOf(repo)
		for _, a := range assets {
			release.Assets = append(release.Assets, wire{a.name, g.url + "/download/" + repo + "/" + a.name})
		}
		json.NewEncoder(w).Encode(release) //nolint:errcheck
		return
	}

	if body, ok := g.pages[r.URL.Path]; ok {
		w.Write([]byte(body)) //nolint:errcheck
		return
	}
	for repo, assets := range g.releases {
		for _, a := range assets {
			if r.URL.Path == "/download/"+repo+"/"+a.name {
				w.Write([]byte(a.body)) //nolint:errcheck
				return
			}
		}
	}
	http.NotFound(w, r)
}

// program is a shell script that says which version it is.
func program(version string) string { return "#!/bin/sh\necho running " + version + "\n" }

// tarGz and zipped pack files, given as name, body, name, body...
func tarGz(t *testing.T, files ...string) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for i := 0; i < len(files); i += 2 {
		if err := tw.WriteHeader(&tar.Header{Name: files[i], Size: int64(len(files[i+1])), Mode: 0o755, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(files[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func zipped(t *testing.T, files ...string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 0; i < len(files); i += 2 {
		w, err := zw.Create(files[i])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(files[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// --- the binary installer ---------------------------------------------------

const binaryTools = `tools:
  - name: scanner
    installer: binary
    repo: o/scanner
    asset_pattern: linux_amd64
`

// binaryCatalog has one binary tool, installed into <fake>/usr/bin.
func binaryCatalog(t *testing.T, s *fakeOS) string {
	t.Helper()
	return catalog(t, map[string]*string{
		"packages/tools.yaml": ptr(binaryTools),
		"config.yaml":         ptr("parallel: false\ninstall_dir: " + s.path("usr/bin") + "\n"),
	})
}

func TestBinaryAssets(t *testing.T) {
	for name, a := range map[string]asset{
		"tar.gz in a folder": {"scanner_1.2_linux_amd64.tar.gz", tarGz(t, "scanner_1.2/README.md", "docs", "scanner_1.2/scanner", program("1.2"))},
		"zip":                {"scanner_1.2_linux_amd64.zip", zipped(t, "LICENSE", "text", "scanner", program("1.2"))},
		"plain program":      {"scanner_linux_amd64", program("1.2")},
	} {
		t.Run(name, func(t *testing.T) {
			s := newFakeOS(t)
			github.release("o/scanner",
				asset{"scanner_1.2_linux_amd64.sha256", "a checksum"},
				asset{"scanner_1.2_windows_amd64.zip", "wrong system"},
				a)
			r := s.run(binaryCatalog(t, s), "install", "scanner")
			wantCode(t, r, 0)
			mustContain(t, r, "scanner installed")
			mustContain(t, s.sh("scanner"), "running 1.2")
			s.wantChanges() // the folder is writable, so no sudo
			if !strings.Contains(s.state(), "scanner") {
				t.Errorf("not recorded:\n%s", s.state())
			}
		})
	}
}

func TestBinaryIntoRootsFolder(t *testing.T) {
	s := newFakeOS(t)
	cfg := binaryCatalog(t, s)
	github.release("o/scanner", asset{"scanner_linux_amd64", program("1.2")})
	s.readOnly("usr/bin")

	r := s.run(cfg, "install", "scanner")
	wantCode(t, r, 0)
	mustContain(t, s.sh("scanner"), "running 1.2")
	got := s.changes()
	if len(got) != 1 || !strings.HasPrefix(got[0], "sudo install -D -m 0755 "+s.path("tmp")) || !strings.HasSuffix(got[0], " "+s.path("usr/bin/scanner")) {
		t.Errorf("commands run: %q", got)
	}
	if left, err := os.ReadDir(s.path("tmp")); err != nil || len(left) != 0 {
		t.Errorf("temp files left behind: %v %v", left, err)
	}
}

func TestBinaryFailures(t *testing.T) {
	const pkg = "scanner_linux_amd64.tar.gz"
	good := tarGz(t, "scanner", program("1.2"))
	for name, tc := range map[string]struct {
		setup func()
		want  string
	}{
		"no such repo or no releases": {func() {}, "GitHub API returned 404 for o/scanner"},
		"rate limit": {func() {
			github.release("o/scanner", asset{pkg, good})
			github.answer("/repos/", http.StatusForbidden)
		}, "GitHub API returned 403 for o/scanner"},
		"no matching asset": {func() {
			github.release("o/scanner", asset{"scanner_windows.zip", good})
		}, `no asset matching "linux_amd64" found for scanner`},
		"download fails": {func() {
			github.release("o/scanner", asset{pkg, good})
			github.answer("/download/", http.StatusInternalServerError)
		}, "HTTP 500"},
		"broken archive": {func() {
			github.release("o/scanner", asset{pkg, "<html>not an archive</html>"})
		}, "extracting " + pkg},
		"truncated archive": {func() {
			github.release("o/scanner", asset{pkg, good[:len(good)/2]})
		}, "extracting " + pkg},
		"program not in the archive": {func() {
			github.release("o/scanner", asset{pkg, tarGz(t, "other", program("1.2"))})
		}, `binary "scanner" not found in archive`},
	} {
		t.Run(name, func(t *testing.T) {
			s := newFakeOS(t)
			tc.setup()
			r := s.run(binaryCatalog(t, s), "install", "scanner")
			wantCode(t, r, 1)
			mustContain(t, r, tc.want, "1 tool(s) failed to install")
			mustNotContain(t, r, "scanner installed")
			if strings.Contains(s.state(), "scanner") {
				t.Errorf("a failed install was recorded:\n%s", s.state())
			}
		})
	}
}

func TestBinarySendsTheToken(t *testing.T) {
	s := newFakeOS(t)
	github.release("o/scanner", asset{"scanner_linux_amd64", program("1.2")})
	cfg := catalog(t, map[string]*string{
		"packages/tools.yaml": ptr(binaryTools),
		"config.yaml":         ptr("github_token: sesame\ninstall_dir: " + s.path("usr/bin") + "\n"),
	})
	wantCode(t, s.run(cfg, "install", "scanner"), 0)
	want := []string{
		"/repos/o/scanner/releases/latest Bearer sesame",
		"/download/o/scanner/scanner_linux_amd64 Bearer sesame",
	}
	if got := github.asked(); !slices.Equal(got, want) {
		t.Errorf("requests: %q, want %q", got, want)
	}
}

// --- /opt/berserk -----------------------------------------------------------

func TestGitToolsStayInTheFakeOpt(t *testing.T) {
	s := newFakeOS(t)
	cfg := catalog(t, map[string]*string{"packages/tools.yaml": ptr("tools:\n  - name: scripts\n    installer: git\n    repo: o/scripts\n")})
	wantCode(t, s.run(cfg, "install", "scripts"), 0)
	s.wantChanges("git clone https://github.com/o/scripts " + optDir + "/scripts")
	if _, err := os.Stat(optDir + "/scripts/.git"); err != nil {
		t.Error(err)
	}
	// Each test starts with an empty one.
	newFakeOS(t)
	if left, err := os.ReadDir(optDir); err != nil || len(left) != 0 {
		t.Errorf("left over from the last test: %v %v", left, err)
	}
}

// tokens returns the Authorization headers of the requests that had one.
func (g *fakeGitHub) tokens() (tokens []string) {
	for _, r := range g.asked() {
		if _, auth, ok := strings.Cut(r, " "); ok {
			tokens = append(tokens, auth)
		}
	}
	return tokens
}
