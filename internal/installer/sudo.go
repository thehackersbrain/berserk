package installer

import (
	"fmt"
	"os"
	"os/exec"
	"slices"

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

// AskForSudo gets the password before a batch of installs or updates starts.
// Parallel ones would otherwise scroll the prompt away. A failure isn't one yet:
// the command that needs root reports it.
func AskForSudo() {
	if _, err := exec.LookPath("sudo"); err != nil || !sudoCanAsk() {
		return
	}
	fmt.Fprintf(os.Stderr, "[berserk] this needs root — enter your password if prompted\n")
	cmd := Command("sudo", "-v")
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	_ = cmd.Run()
}

// NeedsRoot reports whether installing or updating a tool will run sudo, as far
// as can be told beforehand.
func NeedsRoot(tool registry.Tool, opts Options) bool {
	if len(tool.Depends["arch"]) > 0 {
		return true
	}
	switch tool.Installer {
	case "system", "aur":
		return true
	case "binary":
		return !canWrite(opts.InstallDir)
	case "git":
		return !canWrite(GitInstallDir)
	case "npm": // a copy left in /usr by an old berserk
		return opts.Installed && npmHas(SystemPrefix, npmName(tool))
	case "custom":
		return slices.ContainsFunc(tool.Steps, sudoLikely)
	}
	return false
}
