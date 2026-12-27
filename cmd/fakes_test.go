package cmd

// The fake system the end-to-end tests run berserk on. PATH has only the
// stand-ins from testdata/fake.sh and links to basic shell tools, so a command
// without a fake fails the test instead of reaching the real system.

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
)

var fakeCommands = []string{
	"sudo", "npm", "pipx", "cargo", "go", "gem", "git", "pacman", "paru",
	"python3", "pip",
}

// basicTools are what the fakes and custom steps may use for real.
var basicTools = []string{
	"awk", "basename", "bash", "cat", "chmod", "chown", "cp", "curl", "cut", "diff", "dirname",
	"env", "false", "grep", "head", "id", "install", "ln", "ls", "mkdir",
	"mktemp", "mv", "readlink", "rm", "rmdir", "sed", "sh", "sleep", "sort",
	"tail", "tee", "touch", "tr", "true", "uname", "uniq", "wc",
}

type fakeOS struct {
	t    *testing.T
	root string // everything below is inside it
	home string
	vars []string // more environment variables, as NAME=value
	// allowUnexpected keeps commands the fakes don't know from failing the
	// test. Only for testing the fakes themselves.
	allowUnexpected bool
}

func newFakeOS(t *testing.T) *fakeOS {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeOS{t: t, root: root, home: filepath.Join(root, "home")}
	for _, d := range []string{"fakes", "tools", "home", "tmp", "usr/bin", "usr/local/bin"} {
		if err := os.MkdirAll(s.path(d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script, err := filepath.Abs("testdata/fake.sh")
	if err != nil {
		t.Fatal(err)
	}
	// Go only notices an edited script, and reruns cached tests, if they look at it.
	if _, err := os.Stat(script); err != nil {
		t.Fatal(err)
	}
	for _, name := range fakeCommands {
		s.link(script, "fakes/"+name)
	}
	for _, name := range basicTools {
		real, err := exec.LookPath(name)
		if err != nil {
			t.Fatalf("the tests need %s: %v", name, err)
		}
		s.link(real, "tools/"+name)
	}
	github.reset()
	if err := os.RemoveAll(optDir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(optDir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Remove(usrDir) //nolint:errcheck // there's none before the first test
	if err := os.Symlink(s.path("usr"), usrDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if u := s.read("unexpected"); u != "" && !s.allowUnexpected {
			t.Errorf("berserk ran commands the fakes don't know:\n%s", u)
		}
	})
	return s
}

func (s *fakeOS) path(rel ...string) string {
	return filepath.Join(append([]string{s.root}, rel...)...)
}

func (s *fakeOS) link(target, rel string) {
	s.t.Helper()
	if err := os.Symlink(target, s.path(rel)); err != nil {
		s.t.Fatal(err)
	}
}

func (s *fakeOS) env() []string {
	path := []string{
		s.path("fakes"), s.path("tools"), s.path("usr/local/bin"), s.path("usr/bin"),
		// Last, as in Berserk Arch's zshrc.
		filepath.Join(s.home, "go/bin"), filepath.Join(s.home, ".local/bin"), filepath.Join(s.home, ".cargo/bin"),
	}
	// Nothing listens on port 1, so anything that isn't on localhost fails.
	const noNetwork = "http://127.0.0.1:1"
	return append([]string{
		"FAKE=" + s.root,
		"FAKE_OPT=" + optDir,
		"FAKE_USR=" + usrDir,
		"HOME=" + s.home,
		"XDG_STATE_HOME=" + filepath.Join(s.home, "state"),
		"TMPDIR=" + s.path("tmp"),
		"PATH=" + strings.Join(path, ":"),
		"HTTP_PROXY=" + noNetwork, "HTTPS_PROXY=" + noNetwork,
		"http_proxy=" + noNetwork, "https_proxy=" + noNetwork,
		"NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1", // Go skips the proxy there by itself, curl doesn't
		"GORACE=" + os.Getenv("GORACE"),
		"NO_COLOR=1",
		"TERM=dumb",
	}, s.vars...)
}

// run runs berserk on the fake system.
func (s *fakeOS) run(cfg string, args ...string) result {
	s.t.Helper()
	return s.exec(bkBin, append([]string{"--config", cfg}, args...)...)
}

// sh runs a shell script on the fake system, without berserk.
func (s *fakeOS) sh(script string) result {
	s.t.Helper()
	return s.exec(s.path("tools/bash"), "-c", script)
}

func (s *fakeOS) exec(bin string, args ...string) result {
	s.t.Helper()
	c := exec.Command(bin, args...)
	c.Env = s.env()
	c.Dir = s.home
	// No terminal, wherever the tests run.
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var so, se bytes.Buffer
	c.Stdout, c.Stderr = &so, &se
	err := c.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		s.t.Fatalf("running %s: %v", bin, err)
	}
	if strings.Contains(se.String(), "WARNING: DATA RACE") {
		s.t.Errorf("race in %s:\n%s", strings.Join(args, " "), se.String())
	}
	return result{so.String(), se.String(), code, s.home}
}

// read returns a file's contents, or "" when it doesn't exist.
func (s *fakeOS) read(rel string) string {
	s.t.Helper()
	b, err := os.ReadFile(s.path(rel))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		s.t.Fatal(err)
	}
	return string(b)
}

func (s *fakeOS) exists(rel string) bool {
	_, err := os.Stat(s.path(rel))
	return err == nil
}

// set adds lines to one of the files that steer the fakes, listed at the top of
// testdata/fake.sh.
func (s *fakeOS) set(file string, lines ...string) {
	s.t.Helper()
	if err := os.MkdirAll(filepath.Dir(s.path(file)), 0o755); err != nil {
		s.t.Fatal(err)
	}
	body := s.read(file) + strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(s.path(file), []byte(body), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

// clear empties a steering file, or the log.
func (s *fakeOS) clear(file string) {
	s.t.Helper()
	if err := os.RemoveAll(s.path(file)); err != nil {
		s.t.Fatal(err)
	}
}

// readOnly makes a folder root's: only the fake sudo can write to it.
func (s *fakeOS) readOnly(rel string) {
	s.t.Helper()
	if os.Geteuid() == 0 {
		s.t.Skip("root can write anywhere")
	}
	if err := os.Chmod(s.path(rel), 0o555); err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { os.Chmod(s.path(rel), 0o755) }) //nolint:errcheck
}

// probes only look at the system. berserk runs them before most installs.
var probes = []string{"sudo -v", "pipx list --short", "cargo install --list", "gem list",
	"go env GOBIN GOPATH", "gem env user_gemhome"}

// inspects matches what berserk runs after an install, to see what it got.
var inspects = regexp.MustCompile(`^(pipx environment --value PIPX_LOCAL_VENVS|go version -m /.*|gem specification [^ ]+|git (-c [^ ]+ )?-C [^ ]+ (rev-parse HEAD|diff --quiet .*|remote get-url origin)|pacman -Qq -- [^ ]+|pacman (-Rsp|-Si) .*|pacman -Spdd --print-format %n -- [^ ]+ .+|git ls-remote .*)$`)

// changes returns the commands berserk ran, without the probes. The home
// directory is written as ~.
func (s *fakeOS) changes() []string {
	s.t.Helper()
	var out []string
	for _, l := range strings.Split(s.read("log"), "\n") {
		if l != "" && !slices.Contains(probes, l) && !inspects.MatchString(l) {
			out = append(out, strings.ReplaceAll(l, s.home+"/", "~/"))
		}
	}
	return out
}

// wantChanges checks the commands run since the last call, and clears the log.
func (s *fakeOS) wantChanges(want ...string) {
	s.t.Helper()
	if got := s.changes(); !slices.Equal(got, want) {
		s.t.Errorf("commands run:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	s.clear("log")
}

func (s *fakeOS) state() string {
	s.t.Helper()
	return s.read("home/state/berserk/installed.yaml")
}

// --- the fakes themselves ---------------------------------------------------

func TestFakesKeepTheRealSystemOut(t *testing.T) {
	for name, tc := range map[string]struct {
		script string
		code   int
	}{
		"no fake for a command":    {"pacman-conf --repo-list", 127},
		"unknown command":          {"npm publish", 99},
		"unknown option":           {"pacman -Sy nmap", 99},
		"sudo outside the dir":     {"sudo touch /etc/berserk-test", 99},
		"sudo climbing out":        {`sudo touch "$FAKE/../berserk-test"`, 99},
		"sudo relative climb":      {"sudo touch ../../berserk-test", 99},
		"clone outside the dir":    {"sudo git clone https://x/y /usr/share/berserk-test", 99},
		"npm prefix outside":       {"npm install -g --prefix /usr/local x", 99},
		"sudo inside the test dir": {`sudo touch "$FAKE/usr/ok" && test -e "$FAKE/usr/ok"`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := newFakeOS(t)
			s.allowUnexpected = true
			r := s.sh(tc.script)
			wantCode(t, r, tc.code)
			if got := s.exists("unexpected"); got != (tc.code == 99) {
				t.Errorf("recorded as unexpected: %v\n%s", got, r.out())
			}
		})
	}
}

func TestFakesFailOnDemand(t *testing.T) {
	s := newFakeOS(t)
	s.set("fail", "npm install*bad*")
	wantCode(t, s.sh("sudo npm install -g good"), 0)
	wantCode(t, s.sh("sudo npm install -g bad"), 1)
	s.clear("fail")
	wantCode(t, s.sh("sudo npm install -g bad"), 0)
	s.wantChanges("sudo npm install -g good", "sudo npm install -g bad", "sudo npm install -g bad")
}

func TestFakeNpmActsLikeNpm12(t *testing.T) {
	s := newFakeOS(t)
	s.set("npm-scripts", "@o/tool")
	const dir = "usr/lib/node_modules/@o/tool"

	wantCode(t, s.sh("npm install -g @o/tool"), 243) // /usr needs root

	r := s.sh("sudo npm install -g @o/tool@latest")
	wantCode(t, r, 0)
	mustContain(t, r, "install scripts blocked")
	if s.exists(dir + "/built") {
		t.Error("the install script ran without being allowed")
	}

	r = s.sh("sudo npm install -g --dangerously-allow-all-scripts @o/tool@latest && tool")
	wantCode(t, r, 0)
	mustContain(t, r, "tool 1.0.0 from npm")
	mustNotContain(t, r, "blocked")
	if !s.exists(dir + "/built") {
		t.Error("the install script didn't run")
	}

	r = s.sh("sudo npm uninstall -g @o/tool@latest")
	wantCode(t, r, 1)
	mustContain(t, r, "ERMARGS")
	wantCode(t, s.sh("sudo npm uninstall -g @o/tool"), 0)
	if s.exists(dir) || s.exists("usr/bin/tool") {
		t.Error("npm uninstall left files behind")
	}
	wantCode(t, s.sh("sudo npm uninstall -g @o/tool"), 0) // not an error for npm
}

func TestBerserkOnTheFakeSystem(t *testing.T) {
	s := newFakeOS(t)
	cfg := catalog(t, nil)
	const install = "pipx install git+https://github.com/o/webtool"

	s.set("fail", "pipx install*")
	r := s.run(cfg, "install", "webtool")
	wantCode(t, r, 1)
	mustContain(t, r, "1 tool(s) failed to install")
	mustNotContain(t, r, "webtool installed")
	s.wantChanges(install)
	if st := s.state(); strings.Contains(st, "webtool") {
		t.Errorf("a failed install was recorded:\n%s", st)
	}

	s.clear("fail")
	r = s.run(cfg, "install", "webtool")
	wantCode(t, r, 0)
	mustContain(t, r, "webtool installed")
	s.wantChanges(install)
	if st := s.state(); !strings.Contains(st, "webtool") {
		t.Errorf("the install wasn't recorded:\n%s", st)
	}
	mustContain(t, s.sh("webtool"), "webtool 1.0.0 from pipx")
}
