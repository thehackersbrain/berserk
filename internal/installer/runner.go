// Package installer -- handles all the install actions
package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Verbose controls whether commands are echoed to stderr before running.
var Verbose bool

// RunCmd runs a command attached to the terminal.
func RunCmd(name string, args ...string) error { return runCmd(name, args...) }

func runCmd(name string, args ...string) error {
	if Verbose {
		fmt.Fprintf(os.Stderr, "  $ %s %s\n", name, strings.Join(args, " "))
	}
	if name == "sudo" && sudoCanAsk() {
		// Print directly to stderr so this line isn't lost behind pterm's
		// ANSI cursor movement when multiple goroutines are running.
		fmt.Fprintf(os.Stderr, "\n[sudo] password may be required: sudo %s\n", strings.Join(args, " "))
	}
	cmd := Command(name, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %v: %w", name, args, err)
	}
	return nil
}

// canWrite reports whether the current user can write to dir, or create it.
func canWrite(dir string) bool {
	for {
		_, err := os.Stat(dir)
		if parent := filepath.Dir(dir); errors.Is(err, fs.ErrNotExist) && parent != dir {
			dir = parent
			continue
		}
		break
	}
	tmp, err := os.CreateTemp(dir, ".berserk-probe-*")
	if err != nil {
		return false
	}
	tmp.Close()           //nolint:errcheck
	os.Remove(tmp.Name()) //nolint:errcheck
	return true
}
