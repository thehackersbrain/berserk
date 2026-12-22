package distro

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	cases := []struct {
		name, osRelease string
		archMarker      bool
		wantErr         string // "" means supported
	}{
		{"arch", "ID=arch\n", false, ""},
		{"berserkarch", "ID=\"berserkarch\"\nID_LIKE=\"arch\"\n", false, ""},
		{"manjaro", "ID=manjaro\nID_LIKE=arch\n", false, ""},
		{"arch arm", "ID=archarm\nID_LIKE=arch\n", false, ""},
		{"several ID_LIKE", "ID=foo\nID_LIKE='bar arch'\n", false, ""},
		{"derivative without ID_LIKE", "ID=derivative\n", true, ""},
		{"no os-release, arch marker", "", true, ""},

		{"kali", "PRETTY_NAME=\"Kali GNU/Linux Rolling\"\nID=kali\nID_LIKE=debian\n", false, "Kali GNU/Linux Rolling"},
		{"debian", "ID=debian\n", false, "debian"},
		{"ID_LIKE only contains arch as a substring", "ID=foo\nID_LIKE=monarch\n", false, "foo"},
		{"no os-release", "", false, "an unknown system"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			osRelease := filepath.Join(dir, "os-release")
			archRelease := filepath.Join(dir, "arch-release")
			if tc.osRelease != "" {
				if err := os.WriteFile(osRelease, []byte(tc.osRelease), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.archMarker {
				if err := os.WriteFile(archRelease, nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}

			err := check(osRelease, archRelease)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("want supported, got %v", err)
				}
				return
			}
			if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got %v, want ErrUnsupported naming %q", err, tc.wantErr)
			}
		})
	}
}
