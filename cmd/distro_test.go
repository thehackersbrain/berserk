package cmd

import (
	"os/exec"
	"strings"
	"testing"
)

func TestUnsupportedDistro(t *testing.T) {
	cfg := catalog(t, nil)
	for _, args := range [][]string{
		{"list"}, {"search", "web"}, {"search", "info", "webtool"}, {"doctor"},
		{"install", "webtool", "--dry-run"}, {"remove", "webtool", "--dry-run"},
		{"self-update"}, {"sync"}, {"--docker-clean"},
	} {
		out, err := exec.Command(bkKaliBin, append([]string{"--config", cfg}, args...)...).CombinedOutput()
		if err == nil {
			t.Errorf("%v: succeeded on Kali", args)
		}
		for _, want := range []string{"Kali GNU/Linux Rolling", "only supports Arch Linux", "v0.2.7"} {
			if !strings.Contains(string(out), want) {
				t.Errorf("%v: output lacks %q:\n%s", args, want, out)
			}
		}
		if strings.Contains(string(out), "Usage:") {
			t.Errorf("%v: usage text buries the error:\n%s", args, out)
		}
	}
	for _, args := range [][]string{{"--version"}, {"--help"}, {"install", "--help"}} {
		if out, err := exec.Command(bkKaliBin, args...).CombinedOutput(); err != nil {
			t.Errorf("%v: should work anywhere: %v\n%s", args, err, out)
		}
	}
}

// Catalogs written for older berserk versions carry Debian fields.
func TestCatalogWithDebianFieldsStillLoads(t *testing.T) {
	cfg := catalog(t, map[string]*string{"packages/tools.yaml": ptr(`tools:
  - name: exiftool
    installer: system
    arch_package: perl-image-exiftool
    debian_package: libimage-exiftool-perl
    depends:
      arch: [perl]
      debian: [perl-base]
`)})
	r := bk(t, cfg, "search", "info", "exiftool")
	if r.code != 0 || !strings.Contains(r.out(), "perl-image-exiftool") || strings.Contains(r.out(), "perl-base") {
		t.Errorf("info: code %d\n%s", r.code, r.out())
	}
	r = bk(t, cfg, "install", "exiftool", "--dry-run")
	if r.code != 0 || !strings.Contains(r.out(), "[perl]") {
		t.Errorf("install --dry-run: code %d\n%s", r.code, r.out())
	}
}
