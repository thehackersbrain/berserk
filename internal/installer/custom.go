package installer

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/thehackersbrain/berserk/internal/registry"
)

// CustomInstall runs the tool's install steps in one bash, so variables, `cd`
// and functions carry over from step to step.
func CustomInstall(tool registry.Tool) error {
	return runSteps(tool.Name, tool.Steps, "install")
}

// runSteps runs all steps in one bash. what is the job they do, for errors.
func runSteps(name string, steps []string, what string) error {
	// The shell notes here which step it's at. An exit code alone can't tell
	// a finished install from an `exit 0` halfway. It's a file, not a pipe: a
	// step may leave a program running, which would hold a pipe open.
	f, err := os.CreateTemp("", "berserk-steps-*")
	if err != nil {
		return err
	}
	f.Close()                 //nolint:errcheck
	defer os.Remove(f.Name()) //nolint:errcheck

	// The name after the script is what bash calls itself in its own errors.
	cmd := exec.Command("bash", "-c", stepScript(steps, f.Name()), name)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	runErr := cmd.Run()

	note, _ := os.ReadFile(f.Name())
	step, _ := strconv.Atoi(strings.TrimSpace(string(note)))
	switch {
	case step == 0 && runErr != nil:
		return fmt.Errorf("running the %s steps: %w", what, runErr)
	case runErr != nil:
		return fmt.Errorf("step %d of %d failed: %w", step, len(steps), runErr)
	case step != len(steps):
		return fmt.Errorf("step %d of %d ended the %s early", step, len(steps), what)
	}
	return nil
}

// stepScript joins steps into one bash script that writes the number of each
// step to progress before running it, and stops at the first that fails.
func stepScript(steps []string, progress string) string {
	var b strings.Builder
	// Stop at the first failing line, and don't let `curl ... | bash` hide a
	// failed download behind a bash that had nothing to run.
	b.WriteString("set -eo pipefail\n")
	for i, step := range steps {
		header := fmt.Sprintf("\n[custom step %d/%d] %s\n", i+1, len(steps), step)
		if sudoLikely(step) {
			header += "[sudo] this step may prompt for your sudo password\n"
		}
		fmt.Fprintf(&b, "printf %%s %s >&2\n", shellQuote(header))
		fmt.Fprintf(&b, "echo %d >%s\n", i+1, shellQuote(progress))
		// eval keeps a syntax error or an open quote inside its own step.
		fmt.Fprintf(&b, "eval %s\n", shellQuote(step))
		// Needed as well: a step can end with a failure that -e lets pass,
		// such as `false && true`.
		b.WriteString("case $? in 0) ;; *) exit ;; esac\n")
	}
	return b.String()
}

// shellQuote makes s one word that the shell takes literally.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// sudoLikely returns true when a shell step is likely to trigger a sudo
// password prompt — either because it calls sudo directly, or because it
// pipes into a shell (curl | bash, bash <(...)) which may call sudo
// internally without berserk being able to see it.
func sudoLikely(step string) bool {
	lower := strings.ToLower(step)
	for _, pat := range []string{"sudo", "| bash", "| sh", "| zsh", "bash <(", "sh <("} {
		if strings.Contains(lower, pat) {
			return true
		}
	}
	return false
}
