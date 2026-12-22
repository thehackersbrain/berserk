package installer

import (
	"fmt"
	"os"
	"os/exec"
	"sync"
)

// SudoKeepAlive refreshes the sudo credential cache via `sudo -v` before a
// batch of installs or updates begins. Running it once upfront means all
// subsequent sudo calls in parallel goroutines skip the password prompt
// entirely, preventing the prompt from being scrolled off by concurrent
// pterm output. Failures are silently ignored — sudo may be absent, already
// cached, or not required for this batch at all.
func SudoKeepAlive() {
	if _, err := exec.LookPath("sudo"); err != nil {
		return
	}
	fmt.Fprintf(os.Stderr, "[berserk] sudo credentials may be needed for this operation — enter your password if prompted\n")
	cmd := exec.Command("sudo", "-v")
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	_ = cmd.Run()
}

// pkgMgrMu serializes every system-package-manager invocation.
//
// pacman holds /var/lib/pacman/db.lck exclusively for the duration of
// any transaction, so a second concurrent `pacman -S` aborts with
// "unable to lock database". Without this serialization, parallel
// installs (config.parallel: true) collide whenever any tool uses the
// `system` installer or declares `depends:`.
//
// A secondary win: only one sudo prompt can read stdin at a time, so
// holding this mutex during the subprocess prevents two concurrent
// sudos from deadlocking on the password prompt.
var pkgMgrMu sync.Mutex

// runPkgMgrCmd runs a `sudo <args...>` invocation under the package
// manager mutex. assumeYes is consulted purely for the TTY guard: it
// doesn't add `--noconfirm` to args (runPacman does that). We refuse to
// launch into pacman when stdin isn't a terminal AND assumeYes is false —
// otherwise the subprocess would block forever waiting for the
// confirmation prompt that no human is around to answer.
func runPkgMgrCmd(assumeYes bool, args ...string) error {
	if !assumeYes && !stdinIsTerminal() {
		return fmt.Errorf("non-interactive shell detected and -y/--yes not set; rerun with -y to bypass system pkg mgr prompts")
	}
	pkgMgrMu.Lock()
	defer pkgMgrMu.Unlock()
	return runCmd("sudo", args...)
}

// stdinIsTerminal reports whether the process's stdin is attached to a
// TTY. Uses ModeCharDevice rather than pulling in golang.org/x/term —
// good enough for Linux, which is the only platform berserk targets.
func stdinIsTerminal() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}
