package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/pterm/pterm"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

const berserkRepo = "thehackersbrain/berserk"

// selfUpdateClient bounds the GitHub release download. http.DefaultClient
// has no timeout, so a stalled mirror would wedge the process forever.
var selfUpdateClient = &http.Client{Timeout: 5 * time.Minute}

var selfUpdateCmd = &cobra.Command{
	Use:   "self-update",
	Short: "Update berserk itself (through pacman when a package owns it)",
	Long: `Update berserk itself.

When a pacman package owns the running binary (as on Berserk Arch), nothing is
downloaded: berserk offers to run a full system update, "sudo pacman -Syu", and
always asks first, even with --yes. Without a terminal it only prints the
command.

A binary pacman doesn't own (make install, go install) is replaced with the
latest GitHub release.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("finding current executable: %w", err)
		}
		return selfUpdater{
			owner:       pacmanOwner,
			interactive: isInteractive(),
			in:          os.Stdin,
			sysUpdate:   func() error { return fixRunner{}.run("sudo", "pacman", "-Syu") },
			download:    downloadSelf,
		}.run(exe)
	},
}

// selfUpdater holds what self-update depends on, so tests can check the
// decision without pacman, a terminal or the network.
type selfUpdater struct {
	owner       func(path string) (string, error) // owning package, "" if none
	interactive bool
	in          io.Reader
	sysUpdate   func() error
	download    func(exe string) error
}

func (u selfUpdater) run(exe string) error {
	// pacman records real paths, so a symlink to a packaged binary would
	// look unowned, and the download would then replace the wrong file.
	exe, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return fmt.Errorf("resolving current executable: %w", err)
	}
	pkg, err := u.owner(exe)
	if err != nil {
		return err
	}
	if pkg == "" {
		return u.download(exe)
	}

	// Overwriting a packaged file would leave it out of step with pacman's
	// database, and the next system update would replace it anyway.
	printInfo("%s belongs to the pacman package %s, so it's updated with the system:", exe, pkg)
	pterm.Println("  sudo pacman -Syu")
	if !u.interactive {
		return nil
	}
	fmt.Print("Run it now? This updates the whole system. [y/N] ")
	resp, _ := bufio.NewReader(u.in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(resp)) {
	case "y", "yes":
		return u.sysUpdate()
	}
	printInfo("Nothing was updated.")
	return nil
}

// isInteractive reports whether there's a terminal to ask on. It uses a real
// TTY check: /dev/null is a character device too.
func isInteractive() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// pacmanOwner returns the package that owns path, or "" when none does. Any
// other pacman failure is an error, so a packaged binary is never overwritten
// just because the check broke.
func pacmanOwner(path string) (string, error) {
	c := exec.Command("pacman", "-Qqo", "--", path)
	c.Env = append(os.Environ(), "LC_ALL=C")
	var stderr strings.Builder
	c.Stderr = &stderr
	out, err := c.Output()
	switch {
	case err == nil:
		pkg := strings.TrimSpace(string(out))
		if pkg == "" {
			return "", fmt.Errorf("checking which package owns %s: pacman printed nothing", path)
		}
		return pkg, nil
	case errors.Is(err, exec.ErrNotFound), strings.Contains(stderr.String(), "No package owns"):
		return "", nil
	default:
		return "", fmt.Errorf("checking which package owns %s: %w: %s", path, err, strings.TrimSpace(stderr.String()))
	}
}

// downloadSelf replaces exe with the latest GitHub release.
func downloadSelf(exe string) error {
	_, opts, err := loadContext()
	if err != nil {
		return err
	}

	url := fmt.Sprintf(
		"https://github.com/%s/releases/latest/download/berserk-%s-%s",
		berserkRepo, runtime.GOOS, runtime.GOARCH,
	)

	printProgress("Downloading latest berserk...")

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return fmt.Errorf("building request: %w", err)
	}
	if opts.GithubToken != "" {
		req.Header.Set("Authorization", "Bearer "+opts.GithubToken)
	}

	resp, err := selfUpdateClient.Do(req)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != 200 {
		return fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}

	// Stage in the exe's dir when writable (atomic rename), otherwise
	// stage in /tmp and finalize via `sudo install`. The Makefile's
	// default install location is /usr/local/bin which the invoking
	// user typically can't write to without sudo — without this path,
	// `berserk self-update` failed with a confusing "permission denied"
	// for the majority of installed users.
	stageDir := filepath.Dir(exe)
	needsSudo := !dirWritable(stageDir)
	if needsSudo {
		stageDir = "" // /tmp via empty dir to os.CreateTemp
	}

	tmp, err := os.CreateTemp(stageDir, ".berserk-update-*")
	if err != nil {
		return fmt.Errorf("staging download: %w", err)
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck

	if _, err := io.Copy(tmp, resp.Body); err != nil {
		tmp.Close() //nolint:errcheck
		return err
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing staged file: %w", err)
	}

	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}

	if needsSudo {
		// `install` copies (not renames) — works across filesystems and
		// over a running binary on Linux (the kernel keeps the inode of
		// the running text segment open; the path swap is fine).
		installCmd := exec.Command("sudo", "install", "-m", "0755", tmp.Name(), exe)
		installCmd.Stdin = os.Stdin
		installCmd.Stdout = os.Stdout
		installCmd.Stderr = os.Stderr
		if err := installCmd.Run(); err != nil {
			return fmt.Errorf("sudo install %s: %w", exe, err)
		}
	} else {
		if err := os.Rename(tmp.Name(), exe); err != nil {
			return fmt.Errorf("replacing binary: %w", err)
		}
	}

	printOK("berserk updated successfully")
	return nil
}

// dirWritable probes whether the invoking user can create files in dir.
// Used to decide between atomic rename and the sudo-install fallback.
func dirWritable(dir string) bool {
	probe, err := os.CreateTemp(dir, ".berserk-probe-*")
	if err != nil {
		return false
	}
	probe.Close()           //nolint:errcheck
	os.Remove(probe.Name()) //nolint:errcheck
	return true
}

func init() {
	rootCmd.AddCommand(selfUpdateCmd)
}
