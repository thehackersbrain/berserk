package cmd

// End-to-end tests: build the real binary once and drive it as a user
// would, against throwaway catalogs and a fake system (fakes_test.go).
// Nothing here touches the network, docker or the real package managers, and
// the catalog's `run` commands are plain `echo`s that `berserk run` execs via
// /bin/sh.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var bkBin, bkKaliBin string

// optDir stands in for /opt/berserk. It's linked into the binary, so all tests
// share it: newFakeOS empties it, and end-to-end tests can't run in parallel.
var optDir string

// usrDir stands in for the /usr that berserk 0.5.0 installed npm tools into.
// It's a link that newFakeOS points at the running test's own usr.
var usrDir string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "berserk-cli-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// Or every run of a berserk built with -race takes a second longer.
	if err := os.Setenv("GORACE", "atexit_sleep_ms=0"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	optDir = filepath.Join(dir, "opt")
	usrDir = filepath.Join(dir, "usr")
	stopGitHub := github.start()
	bkBin = filepath.Join(dir, "berserk")
	// berserk only runs on Arch-based systems, but CI isn't one: link the test
	// binary against an Arch os-release, and a second one against Kali's.
	bkKaliBin = filepath.Join(dir, "berserk-kali")
	buildFor(dir, bkBin, "ID=arch\n")
	buildFor(dir, bkKaliBin, "PRETTY_NAME=\"Kali GNU/Linux Rolling\"\nID=kali\nID_LIKE=debian\n")
	code := m.Run()
	stopGitHub()
	os.RemoveAll(dir)
	os.Exit(code)
}

func buildFor(dir, bin, osRelease string) {
	osReleasePath := bin + ".os-release"
	if err := os.WriteFile(osReleasePath, []byte(osRelease), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	const pkg = "github.com/thehackersbrain/berserk/internal"
	ldflags := strings.Join([]string{
		"-X " + pkg + "/distro.osReleasePath=" + osReleasePath,
		"-X " + pkg + "/distro.archReleasePath=" + filepath.Join(dir, "no-arch-release"),
		"-X " + pkg + "/installer.GitHubAPI=" + github.url,
		"-X " + pkg + "/installer.GitHubWeb=" + github.url + "/web",
		"-X " + pkg + "/installer.GitInstallDir=" + optDir,
		"-X " + pkg + "/installer.SystemPrefix=" + usrDir,
		"-X " + pkg + "/installer.sudoRefresh=100ms",
		"-X " + pkg + "/installer.RootBinDir=" + usrDir + "/local/bin",
		"-X " + pkg + "/installer.ShareDir=" + usrDir + "/local/share",
		"-X " + pkg + "/installer.ProgramDir=" + usrDir + "/local/lib/berserk",
		"-X " + pkg + "/installer.downloadStall=2s",
		"-X github.com/thehackersbrain/berserk/cmd.defaultConfigDir=" + optDir + "/.catalog",
	}, " ")
	args := []string{"build", "-ldflags", ldflags, "-o", bin}
	if raceEnabled {
		args = append(args, "-race")
	}
	build := exec.Command("go", append(args, "..")...)
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "building berserk:", err)
		os.Exit(1)
	}
}

const baseCategories = `categories:
  - name: web
    description: Web testing
  - name: recon
    description: Recon
  - name: empty
    description: Declared but unused
  - name: linux-cli
    description: CLI containers
  - name: webapp
    description: Web app containers
`

const baseTools = `tools:
  - name: webtool
    description: web only
    category: [web]
    installer: pipx
    repo: o/webtool
  - name: bothtool
    description: web and recon
    category: [web, recon]
    installer: go
    repo: github.com/o/bothtool
  - name: recontool
    description: recon only
    category: [recon]
    installer: pipx
    repo: o/recontool
`

const baseContainers = `- name: Chrome
  description: chrome
  category: [webapp]
  run: "echo RAN:Chrome"
- name: Chromium
  category: [webapp]
  run: "echo RAN:Chromium"
- name: Ungooglechromium
  run: "echo RAN:Ungoogled"
- name: dvwa
  description: damn vulnerable
  category: [web]
  run: "echo RAN:dvwa"
- name: kali-cli
  category: [linux-cli]
  run: "echo RAN:kali"
  runtime_comments:
    - "- note for kali"
- name: VS Codium
  run: "echo RAN:vscodium"
- name: flagged
  run: "echo docker run --name x img"
- name: noflagspot
  run: "echo plain"
- name: emptyrun
  run: "   "
- name: vol
  run: "echo docker run -v ~/berserk/containers/vol/data:/data img"
`

// catalog writes a config dir. files maps relative paths to contents; a
// nil-valued key deletes a default file.
func catalog(t *testing.T, override map[string]*string) string {
	t.Helper()
	files := map[string]*string{
		"categories.yaml":        ptr(baseCategories),
		"packages/tools.yaml":    ptr(baseTools),
		"containers/docker.yaml": ptr(baseContainers),
		"config.yaml":            ptr("parallel: false\n"),
	}
	for k, v := range override {
		files[k] = v
	}
	dir := t.TempDir()
	for rel, body := range files {
		if body == nil {
			continue
		}
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(*body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func ptr(s string) *string { return &s }

type result struct {
	stdout, stderr string
	code           int
	home           string
}

func (r result) out() string { return r.stdout + r.stderr }

// bk runs berserk once on a fresh fake system.
func bk(t *testing.T, cfg string, args ...string) result {
	t.Helper()
	return newFakeOS(t).run(cfg, args...)
}

func mustContain(t *testing.T, r result, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(r.out(), s) {
			t.Errorf("output missing %q\n--- stdout ---\n%s\n--- stderr ---\n%s", s, r.stdout, r.stderr)
		}
	}
}

func mustNotContain(t *testing.T, r result, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if strings.Contains(r.out(), s) {
			t.Errorf("output unexpectedly has %q\n--- stdout ---\n%s\n--- stderr ---\n%s", s, r.stdout, r.stderr)
		}
	}
}

func wantCode(t *testing.T, r result, code int) {
	t.Helper()
	if r.code != code {
		t.Errorf("exit code %d, want %d\n--- stdout ---\n%s\n--- stderr ---\n%s", r.code, code, r.stdout, r.stderr)
	}
}

func wouldInstall(name string) string { return "would install " + name + " via" }

// --- install --category -------------------------------------------------

func TestInstallCategory(t *testing.T) {
	cfg := catalog(t, nil)
	cases := []struct {
		name    string
		args    []string
		want    []string
		notWant []string
		code    int
	}{
		{"single", []string{"-c", "web"},
			[]string{wouldInstall("webtool"), wouldInstall("bothtool")},
			[]string{wouldInstall("recontool")}, 0},
		{"case-insensitive", []string{"-c", "WEB"},
			[]string{wouldInstall("webtool"), wouldInstall("bothtool")}, nil, 0},
		{"comma and space", []string{"-c", "web, recon"},
			[]string{wouldInstall("webtool"), wouldInstall("bothtool"), wouldInstall("recontool")}, nil, 0},
		{"repeated flag", []string{"-c", "web", "-c", "recon"},
			[]string{wouldInstall("webtool"), wouldInstall("recontool")}, nil, 0},
		{"long flag with equals", []string{"--category=Recon"},
			[]string{wouldInstall("recontool"), wouldInstall("bothtool")},
			[]string{wouldInstall("webtool")}, 0},
		{"trailing comma", []string{"-c", "recon,"},
			[]string{wouldInstall("recontool")}, nil, 0},
		{"unknown name fails before installing", []string{"-c", "web,recn"},
			[]string{"unknown category/categories: recn"},
			[]string{wouldInstall("webtool")}, 1},
		{"all unknown", []string{"-c", "nope, nada"},
			[]string{"unknown category/categories: nope, nada"}, nil, 1},
		{"container-only category", []string{"-c", "webapp"},
			[]string{"no installable tools", "webapp", "Docker containers"}, nil, 1},
		{"empty category alone", []string{"-c", "empty"},
			[]string{"no installable tools", "empty"}, nil, 1},
		{"empty category alongside real one", []string{"-c", "empty,recon"},
			[]string{"No tools in category/categories: empty", wouldInstall("recontool")}, nil, 0},
		{"only separators", []string{"-c", " , "},
			[]string{"--category needs at least one category name"}, nil, 1},
		{"positional args rejected", []string{"-c", "web", "webtool"},
			[]string{"--category takes no positional args"}, nil, 1},
		{"exclusive with --all", []string{"-c", "web", "--all"},
			[]string{"none of the others can be"}, nil, 1},
		{"exclusive with --profile", []string{"-c", "web", "-p", "x"},
			[]string{"none of the others can be"}, nil, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := bk(t, cfg, append([]string{"install", "--dry-run"}, tc.args...)...)
			wantCode(t, r, tc.code)
			mustContain(t, r, tc.want...)
			mustNotContain(t, r, tc.notWant...)
		})
	}
}

func TestInstallCategoryInstallsEachToolOnce(t *testing.T) {
	r := bk(t, catalog(t, nil), "install", "--dry-run", "-c", "web,recon,WEB")
	wantCode(t, r, 0)
	if n := strings.Count(r.out(), wouldInstall("bothtool")); n != 1 {
		t.Errorf("bothtool planned %d times, want 1\n%s", n, r.out())
	}
}

func TestInstallCategoryWithoutDeclaredCategories(t *testing.T) {
	// No categories.yaml: tool categories are free-form, and any name is
	// accepted (matching LoadDir's validation).
	cfg := catalog(t, map[string]*string{"categories.yaml": nil, "containers/docker.yaml": nil})
	r := bk(t, cfg, "install", "--dry-run", "-c", "Recon")
	wantCode(t, r, 0)
	mustContain(t, r, wouldInstall("recontool"), wouldInstall("bothtool"))

	r = bk(t, cfg, "install", "--dry-run", "-c", "whatever")
	wantCode(t, r, 1)
	mustContain(t, r, "no installable tools")
}

func TestInstallNoArgsMentionsCategory(t *testing.T) {
	r := bk(t, catalog(t, nil), "install")
	wantCode(t, r, 1)
	mustContain(t, r, "--category")
}

// --- list -d ------------------------------------------------------------

func TestListContainers(t *testing.T) {
	r := bk(t, catalog(t, nil), "list", "-d")
	wantCode(t, r, 0)
	mustContain(t, r, "Chrome", "kali-cli", "VS Codium", "linux-cli", "10 Docker container(s)")
	mustNotContain(t, r, "WARNING")
}

func TestListContainersSurvivesBrokenRegistry(t *testing.T) {
	cfg := catalog(t, map[string]*string{
		"packages/zz-broken.yaml": ptr("tools:\n  - name: broken\n"), // no installer
	})
	if r := bk(t, cfg, "list"); r.code == 0 {
		t.Fatalf("precondition: plain list should fail on the broken registry\n%s", r.out())
	}
	r := bk(t, cfg, "list", "-d")
	wantCode(t, r, 0)
	mustContain(t, r, "kali-cli", "10 Docker container(s)")
}

func TestListContainersWarnsOnUndeclaredCategory(t *testing.T) {
	cfg := catalog(t, map[string]*string{
		"containers/extra.yaml": ptr("- name: odd\n  category: [nosuchcat]\n  run: echo odd\n"),
	})
	r := bk(t, cfg, "list", "-d")
	wantCode(t, r, 0)
	if !strings.Contains(r.stderr, `"nosuchcat"`) {
		t.Errorf("warning should go to stderr:\n%s", r.stderr)
	}
	mustContain(t, r, "odd", "kali-cli", "11 Docker container(s)")
}

func TestListContainersCatalogErrors(t *testing.T) {
	cases := map[string]struct {
		files map[string]*string
		want  []string
	}{
		"old group format": {
			map[string]*string{"containers/docker.yaml": ptr("- name: Linux CLI\n  containers:\n    - name: k\n      run: x\n")},
			[]string{"old group-based container format", "Linux CLI", "berserk sync"},
		},
		"old format with categories key": {
			map[string]*string{"containers/docker.yaml": ptr("- name: Grp\n  categories:\n    - name: c\n      containers: []\n")},
			[]string{"old group-based container format"},
		},
		"duplicate across files": {
			map[string]*string{"containers/b.yaml": ptr("- name: dvwa\n  run: echo again\n")},
			[]string{`container "dvwa" is defined in both`, "b.yaml", "docker.yaml"},
		},
		"duplicate in one file": {
			map[string]*string{"containers/docker.yaml": ptr("- name: a\n  run: x\n- name: a\n  run: y\n")},
			[]string{`container "a" is defined twice`},
		},
		"nameless entry": {
			map[string]*string{"containers/docker.yaml": ptr("- run: x\n")},
			[]string{"entry 1 has no name"},
		},
		"top-level map": {
			map[string]*string{"containers/docker.yaml": ptr("name: a\nrun: x\n")},
			[]string{"parsing", "docker.yaml"},
		},
		"scalar category": {
			map[string]*string{"containers/docker.yaml": ptr("- name: a\n  category: web\n  run: x\n")},
			[]string{"parsing", "docker.yaml"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := bk(t, catalog(t, tc.files), "list", "-d")
			wantCode(t, r, 1)
			mustContain(t, r, tc.want...)
		})
	}
}

func TestListContainersEmptyOrMissing(t *testing.T) {
	for name, files := range map[string]map[string]*string{
		"missing dir":      {"containers/docker.yaml": nil},
		"empty file":       {"containers/docker.yaml": ptr("")},
		"empty list":       {"containers/docker.yaml": ptr("[]\n")},
		"only non-yaml":    {"containers/docker.yaml": nil, "containers/README.md": ptr("# hi\n")},
		"comment-only yml": {"containers/docker.yaml": nil, "containers/a.yml": ptr("# nothing yet\n")},
	} {
		t.Run(name, func(t *testing.T) {
			r := bk(t, catalog(t, files), "list", "-d")
			wantCode(t, r, 0)
			mustContain(t, r, "No Docker catalog found")
		})
	}
}

func TestListContainersReadsYmlAndSubdirs(t *testing.T) {
	cfg := catalog(t, map[string]*string{
		"containers/extra.YML":       ptr("- name: upper-ext\n  run: echo u\n"),
		"containers/sub/nested.yaml": ptr("- name: nested\n  run: echo n\n"),
	})
	r := bk(t, cfg, "list", "-d")
	wantCode(t, r, 0)
	mustContain(t, r, "upper-ext", "nested", "12 Docker container(s)")
}

// --- list -c ------------------------------------------------------------

func TestListCategoriesCountsContainers(t *testing.T) {
	r := bk(t, catalog(t, nil), "list", "-c")
	wantCode(t, r, 0)
	mustContain(t, r, "CONTAINERS", "install --category")
	rows := map[string][]string{}
	for _, line := range strings.Split(r.stdout, "\n") {
		cols := strings.Split(line, "|")
		for i := range cols {
			cols[i] = strings.TrimSpace(cols[i])
		}
		if len(cols) == 4 {
			rows[cols[0]] = cols
		}
	}
	want := map[string][2]string{
		"web":       {"2", "1"},
		"recon":     {"2", "0"},
		"webapp":    {"0", "2"},
		"linux-cli": {"0", "1"},
		"empty":     {"0", "0"},
	}
	for cat, w := range want {
		got, ok := rows[cat]
		if !ok {
			t.Errorf("no row for %q in:\n%s", cat, r.stdout)
			continue
		}
		if got[1] != w[0] || got[2] != w[1] {
			t.Errorf("%s: tools=%s containers=%s, want %s/%s", cat, got[1], got[2], w[0], w[1])
		}
	}
}

func TestListCategoriesWithBrokenContainers(t *testing.T) {
	cfg := catalog(t, map[string]*string{
		"containers/docker.yaml": ptr("- name: Grp\n  containers: []\n"),
	})
	r := bk(t, cfg, "list", "-c")
	wantCode(t, r, 0)
	mustContain(t, r, "old group-based", "web", "recon")
}

// --- search -------------------------------------------------------------

func TestSearchCategoryMatchesContainersExactly(t *testing.T) {
	cfg := catalog(t, nil)
	for _, q := range []string{"web", "WEB", " web "} {
		t.Run(q, func(t *testing.T) {
			r := bk(t, cfg, "search", "-c", q)
			wantCode(t, r, 0)
			mustContain(t, r, "webtool", "bothtool", "dvwa", "1 Docker container result(s)")
			mustNotContain(t, r, "Chromium", "recontool")
		})
	}

	r := bk(t, cfg, "search", "-c", "we")
	mustNotContain(t, r, "dvwa", "Chrome")

	r = bk(t, cfg, "search", "-c", "webapp")
	mustContain(t, r, "Chrome", "Chromium", "2 Docker container result(s)")
	mustNotContain(t, r, "dvwa", "Ungooglechromium")
}

func TestSearchCategoryAndQuery(t *testing.T) {
	r := bk(t, catalog(t, nil), "search", "-c", "webapp", "chromium")
	wantCode(t, r, 0)
	mustContain(t, r, "1 Docker container result(s)", "Chromium")
	mustNotContain(t, r, "RAN:Chrome\n")
}

func TestSearchKeepsContainersWhenCategoryUndeclared(t *testing.T) {
	cfg := catalog(t, map[string]*string{
		"containers/extra.yaml": ptr("- name: kali-gui\n  category: [gui]\n  run: echo g\n"),
	})
	r := bk(t, cfg, "search", "kali")
	wantCode(t, r, 0)
	mustContain(t, r, `"gui"`, "kali-cli", "kali-gui", "2 Docker container result(s)")
}

func TestSearchReportsBadContainerCatalogButShowsTools(t *testing.T) {
	cfg := catalog(t, map[string]*string{
		"containers/docker.yaml": ptr("- name: Grp\n  containers: []\n"),
	})
	r := bk(t, cfg, "search", "webtool")
	wantCode(t, r, 0)
	mustContain(t, r, "docker catalog", "old group-based", "webtool")
}

// --- run ----------------------------------------------------------------

func TestRunPicksContainer(t *testing.T) {
	cfg := catalog(t, nil)
	cases := []struct{ arg, want string }{
		{"Chrome", "RAN:Chrome"},
		{"chrome", "RAN:Chrome"}, // exact, case-insensitive beats substring hits
		{"CHROMIUM", "RAN:Chromium"},
		{"dvwa", "RAN:dvwa"},
		{"DVW", "RAN:dvwa"}, // unique substring
		{"vs codium", "RAN:vscodium"},
		{"ungoogle", "RAN:Ungoogled"},
	}
	for _, tc := range cases {
		t.Run(tc.arg, func(t *testing.T) {
			r := bk(t, cfg, "run", tc.arg)
			wantCode(t, r, 0)
			mustContain(t, r, tc.want)
			// Count output lines, not the ">>> echo RAN:..." command echo.
			if strings.Count("\n"+r.stdout, "\nRAN:") != 1 {
				t.Errorf("expected exactly one container to run:\n%s", r.stdout)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	cfg := catalog(t, nil)
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"run", "chrom"}, []string{"ambiguous: 3 matches", "Chrome", "Chromium", "Ungooglechromium"}},
		{[]string{"run", "nope"}, []string{`no container matched "nope"`}},
		{[]string{"run", "emptyrun"}, []string{"empty run command"}},
		{[]string{"run", "-f", "--rm", "noflagspot"}, []string{"cannot inject --flags"}},
		{[]string{"run"}, []string{"accepts 1 arg"}},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			r := bk(t, cfg, tc.args...)
			wantCode(t, r, 1)
			mustContain(t, r, tc.want...)
			mustNotContain(t, r, "RAN:")
		})
	}
}

func TestRunInjectsFlagsAndShowsComments(t *testing.T) {
	cfg := catalog(t, nil)
	r := bk(t, cfg, "run", "-f", "--rm -e A=1", "flagged")
	wantCode(t, r, 0)
	mustContain(t, r, "docker run --rm -e A=1 --name x img")

	r = bk(t, cfg, "run", "kali-cli")
	wantCode(t, r, 0)
	mustContain(t, r, "Runtime Information", "- note for kali", "RAN:kali")
}

func TestRunCreatesVolumeDirs(t *testing.T) {
	r := bk(t, catalog(t, nil), "run", "vol")
	wantCode(t, r, 0)
	if fi, err := os.Stat(filepath.Join(r.home, "berserk/containers/vol/data")); err != nil || !fi.IsDir() {
		t.Errorf("volume dir not created under HOME: %v\n%s", err, r.out())
	}
}

func TestRunToleratesRegistryProblems(t *testing.T) {
	t.Run("broken registry", func(t *testing.T) {
		cfg := catalog(t, map[string]*string{"packages/zz.yaml": ptr("tools:\n  - name: broken\n")})
		r := bk(t, cfg, "run", "dvwa")
		wantCode(t, r, 0)
		mustContain(t, r, "RAN:dvwa")
	})
	t.Run("undeclared category warns but runs", func(t *testing.T) {
		cfg := catalog(t, map[string]*string{
			"containers/extra.yaml": ptr("- name: odd\n  category: [nosuchcat]\n  run: echo RAN:odd\n"),
		})
		r := bk(t, cfg, "run", "odd")
		wantCode(t, r, 0)
		mustContain(t, r, `"nosuchcat"`, "RAN:odd")
	})
	t.Run("old format refuses to run", func(t *testing.T) {
		cfg := catalog(t, map[string]*string{
			"containers/docker.yaml": ptr("- name: Linux CLI\n  containers:\n    - name: k\n      run: echo RAN:k\n"),
		})
		r := bk(t, cfg, "run", "k")
		wantCode(t, r, 1)
		mustContain(t, r, "berserk sync")
		mustNotContain(t, r, "RAN:")
	})
	t.Run("no catalog", func(t *testing.T) {
		cfg := catalog(t, map[string]*string{"containers/docker.yaml": nil})
		r := bk(t, cfg, "run", "x")
		wantCode(t, r, 1)
		mustContain(t, r, "no Docker catalog found")
	})
}
