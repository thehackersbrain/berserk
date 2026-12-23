package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fakeTesting acts on a temp dir. included says whether pacman's config picks
// up the link, as it does with an unedited berserkarch.conf.
func fakeTesting(t *testing.T, included bool) testingChannel {
	t.Helper()
	dir := t.TempDir()
	c := testingChannel{stanza: filepath.Join(dir, "stanza.conf"), link: filepath.Join(dir, "testing.conf")}
	if err := os.WriteFile(c.stanza, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	c.repos = func() ([]string, error) {
		if _, err := os.Lstat(c.link); err == nil && included {
			if _, err := os.Stat(c.link); err != nil {
				return nil, errors.New("dangling include")
			}
			return []string{"extra", testingRepo, stableRepo}, nil
		}
		return []string{"extra", stableRepo}, nil
	}
	c.run = func(name string, args ...string) error {
		switch args[0] {
		case "ln":
			return os.Symlink(args[2], args[3])
		case "rm":
			return os.Remove(args[2])
		}
		t.Fatalf("unexpected command: %s %v", name, args)
		return nil
	}
	return c
}

func linked(c testingChannel) bool {
	_, err := os.Lstat(c.link)
	return err == nil
}

func TestTestingOrder(t *testing.T) {
	for _, tc := range []struct {
		repos     []string
		on, first bool
	}{
		{[]string{"extra", stableRepo}, false, false},
		{[]string{testingRepo, stableRepo}, true, true},
		{[]string{stableRepo, testingRepo}, true, false},
	} {
		if on, first := testingOrder(tc.repos); on != tc.on || first != tc.first {
			t.Errorf("%v: got %v, %v; want %v, %v", tc.repos, on, first, tc.on, tc.first)
		}
	}
}

func TestTestingEnableDisable(t *testing.T) {
	c := fakeTesting(t, true)
	for i := 0; i < 2; i++ { // the second round is a no-op
		if err := c.enable(); err != nil || !linked(c) {
			t.Fatalf("enable #%d: %v, linked %v", i+1, err, linked(c))
		}
	}
	for i := 0; i < 2; i++ {
		if err := c.disable(); err != nil || linked(c) {
			t.Fatalf("disable #%d: %v, linked %v", i+1, err, linked(c))
		}
	}
}

func TestTestingEnableRollsBackWhenNotIncluded(t *testing.T) {
	c := fakeTesting(t, false)
	if err := c.enable(); err == nil || linked(c) {
		t.Fatalf("got %v, linked %v; want an error and no link", err, linked(c))
	}
}

func TestTestingEnableNeedsStanza(t *testing.T) {
	c := fakeTesting(t, true)
	os.Remove(c.stanza)
	if err := c.enable(); err == nil || linked(c) {
		t.Fatalf("got %v, linked %v; want an error and no link", err, linked(c))
	}
}

func TestTestingDisableRepairsDanglingLink(t *testing.T) {
	c := fakeTesting(t, true)
	if err := c.enable(); err != nil {
		t.Fatal(err)
	}
	os.Remove(c.stanza)
	if err := c.disable(); err != nil || linked(c) {
		t.Fatalf("got %v, linked %v; want the link gone", err, linked(c))
	}
}
