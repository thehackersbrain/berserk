package cmd

// AppImages from GitHub releases: what berserk adds to the menu, and takes away.

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// appImageRuntime is testdata/appimage, compiled, with the mark of an AppImage.
var appImageRuntime = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "berserk-appimage-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir) //nolint:errcheck
	bin := filepath.Join(dir, "runtime")
	build := exec.Command("go", "build", "-ldflags", "-s -w", "-o", bin, "./testdata/appimage")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(bin)
	if err == nil {
		copy(b[8:], "AI\x02")
	}
	return b, err
})

// appImage makes one from name, body, name, body... A body starting with "-> "
// is a link.
func appImage(t *testing.T, version string, files ...string) string {
	t.Helper()
	runtime, err := appImageRuntime()
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	buf.Write(runtime)
	zw := zip.NewWriter(&buf)
	zw.SetOffset(int64(len(runtime)))
	files = append([]string{"version", version}, files...)
	for i := 0; i < len(files); i += 2 {
		h := &zip.FileHeader{Name: files[i]}
		h.SetMode(0o644)
		body, link := strings.CutPrefix(files[i+1], "-> ")
		if link {
			h.SetMode(fs.ModeSymlink | 0o777)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

const scannerEntry = `[Desktop Entry]
Name=Scanner
Exec=AppRun --gui %F
TryExec=AppRun
Icon=org.scanner
Type=Application
MimeType=application/x-scan;
`

// usual is laid out like most AppImages: links in the top folder.
func usual(t *testing.T, version string, more ...string) string {
	t.Helper()
	return appImage(t, version, append([]string{
		"scanner.desktop", "-> usr/share/applications/scanner.desktop",
		"usr/share/applications/scanner.desktop", scannerEntry,
		"org.scanner.png", "-> usr/share/icons/hicolor/64x64/apps/org.scanner.png",
		"usr/share/icons/hicolor/64x64/apps/org.scanner.png", "icon " + version,
		"usr/share/icons/hicolor/64x64/apps/other.png", "not ours",
	}, more...)...)
}

const (
	menuFile = "usr/local/share/applications/scanner.desktop"
	iconFile = "usr/local/share/icons/hicolor/64x64/apps/org.scanner.png"
)

func appImageCatalog(t *testing.T, s *fakeOS) string {
	t.Helper()
	return assetCatalog(t, s, "asset_pattern: '*.AppImage'")
}

// wantFiles checks what's in the menu folder, against the state too.
func (s *fakeOS) wantFiles(want ...string) {
	s.t.Helper()
	var got []string
	filepath.WalkDir(s.path("usr/local/share"), func(path string, d fs.DirEntry, err error) error { //nolint:errcheck
		if err == nil && !d.IsDir() {
			got = append(got, strings.TrimPrefix(path, s.root+"/"))
		}
		return nil
	})
	if !slices.Equal(got, want) {
		s.t.Errorf("menu files: %q, want %q", got, want)
	}
	var recorded []string
	for _, f := range s.entry("scanner").Files {
		real, err := filepath.EvalSymlinks(f)
		if err != nil {
			s.t.Error(err)
		}
		recorded = append(recorded, strings.TrimPrefix(real, s.root+"/"))
	}
	if !slices.Equal(recorded, want) {
		s.t.Errorf("recorded: %q, want %q", recorded, want)
	}
}

func TestAppImage(t *testing.T) {
	for _, root := range []bool{false, true} {
		s := newFakeOS(t)
		if root {
			s.readOnly("usr/bin")
			if err := os.Mkdir(s.path("usr/local/share"), 0o755); err != nil {
				t.Fatal(err)
			}
			s.readOnly("usr/local/share")
		}
		cfg := appImageCatalog(t, s)
		github.release("o/scanner", asset{"Scanner-1.0_x64.app.tar.gz", "for a Mac"}, asset{"Scanner-1.0.AppImage.tar.gz", "x"},
			asset{"Scanner-1.0.AppImage", usual(t, "1.0")}, asset{"Scanner-1.0.AppImage.sig", "x"}, asset{"Scanner-1.0.AppImage.zsync", "x"})
		r := s.run(cfg, "install", "scanner")
		wantCode(t, r, 0)
		mustNotContain(t, r, "without its menu entry")
		mustContain(t, s.sh("scanner"), "running 1.0")
		s.wantFiles(menuFile, iconFile)

		bin := s.entry("scanner").Bins[0]
		want := strings.NewReplacer("Exec=AppRun --gui", "Exec="+bin+" --gui", "TryExec=AppRun\n", "").Replace(scannerEntry)
		if got := s.read(menuFile); got != strings.TrimSpace(want) && got != want {
			t.Errorf("menu entry:\n%s\nwant:\n%s", got, want)
		}
		for file, mode := range map[string]fs.FileMode{menuFile: 0o644, iconFile: 0o644, filepath.Dir(iconFile): 0o755} {
			if info, err := os.Stat(s.path(file)); err != nil || info.Mode().Perm() != mode {
				t.Errorf("%s: %v %v", file, info, err)
			}
		}
		if left, err := os.ReadDir(s.path("tmp")); err != nil || len(left) != 0 {
			t.Errorf("temp files left behind: %v %v", left, err)
		}

		// Nothing new: nothing is downloaded.
		before := len(github.asked())
		wantCode(t, s.run(cfg, "update", "--tools"), 0)
		for _, r := range github.asked()[before:] {
			if strings.HasPrefix(r, "/download/") {
				t.Errorf("downloaded again: %s", r)
			}
		}

		// The next release has another icon size, and no longer the old one.
		github.tag("o/scanner", "v2.0.0")
		next := "usr/share/icons/hicolor/128x128/apps/org.scanner.png"
		github.release("o/scanner", asset{"Scanner-2.0.AppImage", appImage(t, "2.0", "scanner.desktop", scannerEntry, next, "icon 2.0")})
		mustContain(t, s.run(cfg, "update", "--tools", "--dry-run"), "v1.0.0 -> v2.0.0")
		wantCode(t, s.run(cfg, "update", "--tools"), 0)
		mustContain(t, s.sh("scanner"), "running 2.0")
		s.wantFiles(menuFile, strings.Replace(iconFile, "64x64", "128x128", 1))

		bins := s.entry("scanner").Bins
		wantCode(t, s.run(cfg, "remove", "scanner"), 0)
		s.wantGone("scanner", bins)
		s.wantFiles()
	}
}

func TestAppImageMenuVariants(t *testing.T) {
	for name, tc := range map[string]struct {
		files []string
		want  []string
		says  string
	}{
		"icon only in the top folder": {
			[]string{"scanner.desktop", scannerEntry, "org.scanner.svg", "<svg/>"},
			[]string{menuFile, "usr/local/share/pixmaps/org.scanner.svg"}, "",
		},
		"icon is a link to another folder": {
			[]string{"scanner.desktop", scannerEntry, "org.scanner.png", "-> opt/scanner/logo.png", "opt/scanner/logo.png", "x"},
			[]string{menuFile, "usr/local/share/pixmaps/org.scanner.png"}, "",
		},
		"icon link leads out": {
			[]string{"scanner.desktop", scannerEntry, "org.scanner.png", "-> /etc/passwd"},
			[]string{menuFile}, "",
		},
		"icon link leads out with dots": {
			[]string{"scanner.desktop", scannerEntry, "org.scanner.png", "-> ../../../../../../../../etc/passwd"},
			[]string{menuFile}, "",
		},
		"no icon":       {[]string{"scanner.desktop", scannerEntry}, []string{menuFile}, ""},
		"no menu entry": {nil, nil, ""},
		"can't unpack":  {[]string{"broken", ""}, nil, "installed, but without its menu entry"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newFakeOS(t)
			github.release("o/scanner", asset{"Scanner.AppImage", appImage(t, "1.0", tc.files...)})
			r := s.run(appImageCatalog(t, s), "install", "scanner")
			wantCode(t, r, 0)
			if tc.says == "" {
				mustNotContain(t, r, "without its menu entry")
			} else {
				mustContain(t, r, tc.says)
			}
			mustContain(t, s.sh("scanner"), "running 1.0")
			s.wantFiles(tc.want...)
		})
	}
}

// berserk 0.8 installed AppImages too, but only the program.
func TestAppImageFromOlderBerserk(t *testing.T) {
	s := newFakeOS(t)
	cfg := appImageCatalog(t, s)
	github.release("o/scanner", asset{"Scanner.AppImage", usual(t, "1.0")})
	wantCode(t, s.run(cfg, "install", "scanner"), 0)
	files := s.entry("scanner").Files
	for _, f := range files {
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}
	state := s.path("home/state/berserk/installed.yaml")
	text, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}
	old, _, found := strings.Cut(string(text), "        files:")
	if _, version, ok := strings.Cut(string(text), "        version:"); found && ok {
		old += "        version:" + version
	}
	if err := os.WriteFile(state, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s.wantFiles()

	mustContain(t, s.run(cfg, "update", "--tools", "--dry-run"), "would add scanner to the menu")
	s.wantFiles()
	before := len(github.asked())
	r := s.run(cfg, "update", "--tools")
	wantCode(t, r, 0)
	mustContain(t, r, "scanner is in the menu now")
	s.wantFiles(menuFile, iconFile)
	for _, r := range github.asked()[before:] {
		if strings.HasPrefix(r, "/download/") {
			t.Errorf("downloaded again: %s", r)
		}
	}
	mustNotContain(t, s.run(cfg, "update", "--tools"), "in the menu")
}

// The way pe-bear and en-croissant move: their old steps wrote the same files,
// and the entry keeps the steps that delete them.
func TestCustomToAppImage(t *testing.T) {
	s := newFakeOS(t)
	bin, menu := s.path("usr/bin/scanner"), s.path(menuFile)
	entry := func(fields string) string {
		return catalog(t, map[string]*string{
			"packages/tools.yaml": ptr("tools:\n  - name: scanner\n    repo: o/scanner\n    bins: [scanner]\n" + fields +
				"    remove_steps:\n      - rm -f " + bin + " " + menu + "\n"),
			"config.yaml": ptr("install_dir: " + s.path("usr/bin") + "\n"),
		})
	}
	github.release("o/scanner", asset{"Scanner.AppImage", usual(t, "1.0")})
	custom := entry("    installer: custom\n    steps:\n      - printf '#!/bin/sh\\necho by hand' > " + bin + " && chmod +x " + bin +
		"\n      - mkdir -p " + filepath.Dir(menu) + " && echo old > " + menu + "\n")
	wantCode(t, s.run(custom, "install", "scanner"), 0)
	mustContain(t, s.sh("scanner"), "by hand")

	cfg := entry("    installer: binary\n    asset_pattern: '*.AppImage'\n")
	wantCode(t, s.run(cfg, "update", "--tools"), 0)
	mustContain(t, s.sh("scanner"), "running 1.0")
	s.wantFiles(menuFile, iconFile)
	if strings.Contains(s.read(menuFile), "old") {
		t.Error("still the old menu entry")
	}

	// And back, which takes the AppImage's own files away.
	wantCode(t, s.run(custom, "update", "--tools"), 0)
	mustContain(t, s.sh("scanner"), "by hand")
	if s.exists(iconFile) {
		t.Error("the icon is still there")
	}
	if strings.TrimSpace(s.read(menuFile)) != "old" {
		t.Error("the custom steps' own menu entry is gone")
	}
}

// A slow download goes on as long as something arrives; one that stops doesn't.
func TestSlowDownloads(t *testing.T) {
	body := program("slow")
	// from installs a tool from a server that waits after every 6 bytes.
	from := func(t *testing.T, wait time.Duration) (*fakeOS, result) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			for part := range slices.Chunk([]byte(body), 6) {
				w.Write(part) //nolint:errcheck
				w.(http.Flusher).Flush()
				select {
				case <-time.After(wait):
				case <-r.Context().Done():
					return
				}
			}
		}))
		t.Cleanup(srv.Close)
		s := newFakeOS(t)
		github.release("o/scanner", asset{"scanner", ""})
		github.moved("/download/o/scanner/scanner", srv.URL)
		return s, s.run(assetCatalog(t, s, "asset_pattern: scanner"), "install", "scanner")
	}
	t.Run("slow", func(t *testing.T) {
		s, r := from(t, 600*time.Millisecond) // over 2 seconds in total, the limit without data
		wantCode(t, r, 0)
		mustContain(t, s.sh("scanner"), "running slow")
	})
	t.Run("stalled", func(t *testing.T) {
		_, r := from(t, time.Minute)
		wantCode(t, r, 1)
		mustContain(t, r, "downloading scanner: the server sent nothing for 2s")
	})
}
