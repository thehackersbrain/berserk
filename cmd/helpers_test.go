package cmd

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/thehackersbrain/berserk/internal/docker"
)

func TestNormalizeCategories(t *testing.T) {
	cases := []struct {
		in, want []string
	}{
		{nil, nil},
		{[]string{}, nil},
		{[]string{"", " ", "\t"}, nil},
		{[]string{"web"}, []string{"web"}},
		{[]string{" web", "recon ", " a b "}, []string{"web", "recon", "a b"}},
		{[]string{"Web", "web"}, []string{"Web", "web"}}, // dedup is ToolsForCategories' job
	}
	for _, tc := range cases {
		if got := normalizeCategories(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("normalizeCategories(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPickContainer(t *testing.T) {
	cs := []docker.Container{
		{Name: "nmap-scan"},
		{Name: "nmap"},
		{Name: "Chrome"},
		{Name: "Chromium"},
		{Name: "solo-thing"},
	}
	cases := []struct {
		name, want, err string
	}{
		{"nmap", "nmap", ""},
		{"NMAP", "nmap", ""},
		{"chrome", "Chrome", ""},
		{"chromium", "Chromium", ""},
		{"solo", "solo-thing", ""},
		{"scan", "nmap-scan", ""},
		{"chr", "", "ambiguous: 2 matches"},
		{"nma", "", "ambiguous: 2 matches"},
		{"zzz", "", "no container matched"},
		{"", "", "ambiguous: 5 matches"},
	}
	for _, tc := range cases {
		got, err := pickContainer(cs, tc.name)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("pickContainer(%q): err %v, want %q", tc.name, err, tc.err)
			}
			continue
		}
		if err != nil || got.Name != tc.want {
			t.Errorf("pickContainer(%q) = %q, %v; want %q", tc.name, got.Name, err, tc.want)
		}
	}
	if _, err := pickContainer(nil, "x"); err == nil {
		t.Error("empty catalog should not match")
	}
}

func TestRewriteDataDirPaths(t *testing.T) {
	cfg := t.TempDir()
	run := "docker run -v ~/berserk/containers/kali/:/root -v ~/berserk/docker/x:/c -v ~/btweak/docker/y:/d img"

	if got := rewriteBtweakPaths(cfg, run); got != "docker run -v ~/berserk/containers/kali/:/root -v ~/berserk/docker/x:/c -v ~/berserk/docker/y:/d img" {
		t.Errorf("default data dir: got %q", got)
	}

	if err := os.WriteFile(filepath.Join(cfg, "config.yaml"), []byte("docker_data_dir: ~/berserk/data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := "docker run -v ~/berserk/data/containers/kali/:/root -v ~/berserk/data/docker/x:/c -v ~/berserk/data/docker/y:/d img"
	if got := rewriteBtweakPaths(cfg, run); got != want {
		t.Errorf("custom data dir:\n got %q\nwant %q", got, want)
	}
}

func TestDataDirFromTheUsersConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "berserk"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "berserk/config.yaml"), []byte("docker_data_dir: /srv/data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := dockerDataDir(defaultConfigDir); got != "/srv/data" {
		t.Errorf("got %q", got)
	}
	if got := displayDockerDataDir(t.TempDir()); got != "~/berserk" {
		t.Errorf("with --config: got %q", got)
	}
}
