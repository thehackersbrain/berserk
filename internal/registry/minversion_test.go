package registry

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckVersion(t *testing.T) {
	for _, tc := range []struct {
		catalog, berserk string
		tooOld           bool
	}{
		{"min_berserk: 0.8.0", "v0.6.0", true},
		{"min_berserk: 0.8.0", "v0.8.0", false},
		{"min_berserk: 0.8.0", "0.8.1", false},
		{"min_berserk: 0.8.0", "v0.10.0", false}, // not compared as text
		{"min_berserk: 0.10.0", "v0.9.9", true},
		{"min_berserk: 1.0", "v0.99.0", true},
		{"min_berserk: 0.10", "v0.10.0", false}, // YAML would call this 0.1
		{"min_berserk: v0.8.0", "v0.7.0", true},
		// A release candidate can do what its release will.
		{"min_berserk: 0.8.0", "v0.8.0rc1", false},
		{"min_berserk: 0.8.0", "v0.8.0-rc1", false},
		{"min_berserk: 0.8.1", "v0.8.0rc1", true},
		{"min_berserk: 0.8.0rc2", "v0.8.0rc1", true},
		{"min_berserk: 0.8.0rc2", "v0.8.0rc10", false},
		{"min_berserk: 0.8.0rc2", "v0.8.0", false},
		{"min_berserk: 0.8.0", "dev", false}, // built by hand
		{"other: x", "v0.1.0", false},
		{"", "v0.1.0", false},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "catalog.yaml"), []byte(tc.catalog), 0o644); err != nil {
			t.Fatal(err)
		}
		err := CheckVersion(dir, tc.berserk)
		if tc.tooOld != errors.Is(err, ErrBerserkTooOld) || (!tc.tooOld && err != nil) {
			t.Errorf("%q with berserk %s: got %v, want too old: %v", tc.catalog, tc.berserk, err, tc.tooOld)
		}
	}

	if err := CheckVersion(t.TempDir(), "v0.6.0"); err != nil {
		t.Errorf("without catalog.yaml: %v", err)
	}
	for _, bad := range []string{"min_berserk: soon", "min_berserk: [", "min_berserk: 0.8.0.1"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "catalog.yaml"), []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := CheckVersion(dir, "v0.6.0"); err == nil || errors.Is(err, ErrBerserkTooOld) || !strings.Contains(err.Error(), "catalog.yaml") {
			t.Errorf("%q: got %v, want an error about catalog.yaml", bad, err)
		}
	}
}
