package cmd

// What upstreams really publish, for the binary installer.

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

// bz2Tar has a `scanner` that says "running bz2". Go can't write bzip2.
const bz2Tar = `QlpoOTFBWSZTWe0JJi8AAIP7hMqQAEB4APqAACB64Z4QAACACCAAdCEnqaDTRoaGmmTTZQZImjQ9TQ0ADQPu5QY0ggPcACRdF4Sp
7gqEkBhRIcNmWTeYrOj/iaIjHEQgBRSD/LV3jSMmnWWoFfUjUpRpOYTDJbjp1szAHMRzBEQD8XckU4UJDtCSYvA=`

func packed(t *testing.T, format, data string) string {
	t.Helper()
	var buf bytes.Buffer
	var w io.WriteCloser
	var err error
	switch format {
	case "gz":
		w = gzip.NewWriter(&buf)
	case "xz":
		w, err = xz.NewWriter(&buf)
	case "zst":
		w, err = zstd.NewWriter(&buf)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func unpacked(t *testing.T, tgz string) string {
	t.Helper()
	r, err := gzip.NewReader(strings.NewReader(tgz))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// assetCatalog has one binary tool, with these extra fields.
func assetCatalog(t *testing.T, s *fakeOS, fields string) string {
	t.Helper()
	return catalog(t, map[string]*string{
		"packages/tools.yaml": ptr("tools:\n  - {name: scanner, installer: binary, repo: o/scanner, " + fields + "}\n"),
		"config.yaml":         ptr("install_dir: " + s.path("usr/bin") + "\n"),
	})
}

func TestBinaryFormats(t *testing.T) {
	bz2, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(bz2Tar, "\n", ""))
	if err != nil {
		t.Fatal(err)
	}
	tar := unpacked(t, tarGz(t, "dir/scanner", program("x")))
	for name, tc := range map[string]struct{ body, want string }{
		"scanner_linux.tar.xz":  {packed(t, "xz", tar), "running x"},
		"scanner_linux.txz":     {packed(t, "xz", tar), "running x"},
		"scanner_linux.tar.zst": {packed(t, "zst", tar), "running x"},
		"scanner_linux.tar.bz2": {string(bz2), "running bz2"},
		"scanner_linux.tar":     {tar, "running x"},
		"scanner_linux.gz":      {packed(t, "gz", program("x")), "running x"},
		"scanner_linux.xz":      {packed(t, "xz", program("x")), "running x"},
		"scanner_linux.zst":     {packed(t, "zst", program("x")), "running x"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newFakeOS(t)
			// Packages for other systems, which berserk can't use.
			github.release("o/scanner", asset{"scanner_linux.apk", "x"}, asset{"scanner_linux.deb", "x"},
				asset{name, tc.body}, asset{"scanner_linux.rpm", "x"}, asset{name + ".sha256sum", "x"})
			cfg := assetCatalog(t, s, "asset_pattern: scanner_linux")
			wantCode(t, s.run(cfg, "install", "scanner"), 0)
			mustContain(t, s.sh("scanner"), tc.want)

			github.release("o/scanner", asset{name, "not what the name says"})
			if strings.Count(name, ".") > 0 {
				r := s.run(cfg, "update", "scanner")
				wantCode(t, r, 1)
				mustContain(t, r, "extracting "+name)
				mustContain(t, s.sh("scanner"), tc.want) // the old one still works
			}
		})
	}
	t.Run("only packages berserk can't use", func(t *testing.T) {
		s := newFakeOS(t)
		github.release("o/scanner", asset{"scanner_linux.deb", "x"}, asset{"scanner_linux.snap", "x"})
		r := s.run(assetCatalog(t, s, "asset_pattern: scanner_linux"), "install", "scanner")
		wantCode(t, r, 1)
		mustContain(t, r, "no asset matching")
	})
}

func TestAssetPattern(t *testing.T) {
	names := []string{
		"scanner_1.2_linux_amd64_musl.zip", "scanner-extra_1.2_linux_amd64.zip",
		"scanner_1.2_linux_amd64.zip", "scanner_1.2_linux_amd64.zip.sig",
	}
	for pattern, want := range map[string]string{
		"scanner_*_linux_amd64.zip": "scanner_1.2_linux_amd64.zip",
		"*_linux_amd64_musl.zip":    "scanner_1.2_linux_amd64_musl.zip",
		"scanner*linux*musl*":       "scanner_1.2_linux_amd64_musl.zip",
		"scanner-extra":             "scanner-extra_1.2_linux_amd64.zip",
		"scanner_*_linux":           "", // with a * it's the whole name
		"scanner.*.zip":             "", // and a dot is just a dot
	} {
		t.Run(pattern, func(t *testing.T) {
			s := newFakeOS(t)
			var assets []asset
			for _, n := range names {
				assets = append(assets, asset{n, zipped(t, "scanner", program(n))})
			}
			github.release("o/scanner", assets...)
			r := s.run(assetCatalog(t, s, "asset_pattern: '"+pattern+"'"), "install", "scanner")
			if want == "" {
				wantCode(t, r, 1)
				mustContain(t, r, "no asset matching")
				return
			}
			wantCode(t, r, 0)
			mustContain(t, s.sh("scanner"), "running "+want)
		})
	}
}

func TestBinaryWithSeveralCommands(t *testing.T) {
	const fields = "asset_pattern: linux, bins: [frpc, frps]"
	both := func(v string) string {
		return tarGz(t, "frp/completions/frpc", "not this one", "frp/frpc", program("c"+v), "frp/frps", program("s"+v), "frp/frpc.toml", "x")
	}
	t.Run("both, and nothing else", func(t *testing.T) {
		for _, root := range []bool{false, true} {
			s := newFakeOS(t)
			github.release("o/scanner", asset{"frp_linux.tar.gz", both("1")})
			if root {
				s.readOnly("usr/bin")
			}
			cfg := assetCatalog(t, s, fields)
			wantCode(t, s.run(cfg, "install", "scanner"), 0)
			mustContain(t, s.sh("frpc"), "running c1")
			mustContain(t, s.sh("frps"), "running s1")
			if s.exists("usr/bin/scanner") {
				t.Error("installed something under the catalog's name")
			}
			bins := s.entry("scanner").Bins
			if len(bins) != 2 {
				t.Errorf("recorded %q", bins)
			}
			left, err := os.ReadDir(s.path("usr/bin"))
			if err != nil || len(left) != 2 {
				t.Errorf("in the folder: %v %v", left, err)
			}
			wantCode(t, s.run(cfg, "remove", "scanner"), 0)
			s.wantGone("scanner", bins)
		}
	})
	t.Run("one is missing", func(t *testing.T) {
		s := newFakeOS(t)
		github.release("o/scanner", asset{"frp_linux.tar.gz", both("1")})
		cfg := assetCatalog(t, s, fields)
		wantCode(t, s.run(cfg, "install", "scanner"), 0)
		github.release("o/scanner", asset{"frp_linux.tar.gz", tarGz(t, "frpc", program("c2"))})
		r := s.run(cfg, "update", "scanner")
		wantCode(t, r, 1)
		mustContain(t, r, `"frps" not found`)
		mustContain(t, s.sh("frpc"), "running c1") // not half an update
	})
	t.Run("a plain program has one name", func(t *testing.T) {
		s := newFakeOS(t)
		github.release("o/scanner", asset{"tool_linux", program("1")})
		wantCode(t, s.run(assetCatalog(t, s, "asset_pattern: linux, bins: [proxy]"), "install", "scanner"), 0)
		mustContain(t, s.sh("proxy"), "running 1")

		s = newFakeOS(t)
		github.release("o/scanner", asset{"tool_linux", program("1")})
		r := s.run(assetCatalog(t, s, fields), "install", "scanner")
		wantCode(t, r, 1)
		mustContain(t, r, "tool_linux is a single file", "frpc, frps")
	})
}
