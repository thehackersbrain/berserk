package installer

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/thehackersbrain/berserk/internal/registry"
)

// Command is exec.Command, for anything that may run sudo. Without a terminal,
// sudo can't ask for the password, and each try counts as a failed login: three
// of them lock the user out of sudo for ten minutes. With -n it fails right
// away and leaves the login count alone.
func Command(name string, args ...string) *exec.Cmd {
	if name == "sudo" && !sudoCanAsk() {
		args = append([]string{"-n"}, args...)
	}
	return exec.Command(name, args...)
}

// sudoCanAsk reports whether sudo has a way to get the password. It asks on
// /dev/tty, so a redirected stdin doesn't matter.
func sudoCanAsk() bool {
	if os.Getenv("SUDO_ASKPASS") != "" {
		return true
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	tty.Close() //nolint:errcheck
	return true
}

// sudoRefresh is how often a batch renews sudo's memory of the password, which
// lasts 5 minutes by default. A variable so tests can replace it; it has to stay
// a plain string for that.
var sudoRefresh = "4m"

var (
	sudoMu   sync.Mutex
	sudoWarm bool // keepSudoWarm is at it
)

// AskForSudo gets the password before a batch of installs or updates starts,
// and keeps sudo from asking again until berserk ends. Parallel installs would
// otherwise scroll the prompt away. A failure isn't one yet: the command that
// needs root reports it.
func AskForSudo() {
	sudoMu.Lock()
	defer sudoMu.Unlock()
	if sudoWarm {
		return
	}
	if _, err := exec.LookPath("sudo"); err != nil || !sudoCanAsk() {
		return
	}
	fmt.Fprintf(os.Stderr, "[berserk] this needs root — enter your password if prompted\n")
	cmd := Command("sudo", "-v")
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if cmd.Run() == nil {
		sudoWarm = true
		go keepSudoWarm()
	}
}

// keepSudoWarm ends with berserk. With -n it never asks in the middle of an
// install: if sudo has forgotten the password after all, it stops, and the next
// command that needs root asks as usual.
func keepSudoWarm() {
	every, err := time.ParseDuration(sudoRefresh)
	if err != nil {
		panic(err)
	}
	for {
		time.Sleep(every)
		if exec.Command("sudo", "-n", "-v").Run() != nil {
			sudoMu.Lock()
			sudoWarm = false
			sudoMu.Unlock()
			return
		}
	}
}

// NeedsRoot reports whether installing or updating a tool will run sudo, as far
// as can be told beforehand.
func NeedsRoot(tool registry.Tool, opts Options) bool {
	if len(tool.Depends["arch"]) > 0 || NeedsRootToLink(tool, opts.Recorded) {
		return true
	}
	if Moving(opts.Recorded, tool) {
		if opts.Recorded.Installer == "system" || slices.ContainsFunc(opts.Recorded.Bins, func(b string) bool { return !canWrite(filepath.Dir(b)) }) {
			return true
		}
	}
	switch tool.Installer {
	case "system", "aur":
		return true
	case "binary":
		return !canWrite(opts.InstallDir)
	case "git":
		return !canWrite(GitInstallDir)
	case "npm": // a copy left in /usr by an old berserk
		return opts.installed(tool) && npmHas(SystemPrefix, npmName(tool))
	case "custom":
		return slices.ContainsFunc(tool.Steps, sudoLikely)
	}
	return false
}
