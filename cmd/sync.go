package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"

	"github.com/pterm/pterm"
	"github.com/spf13/cobra"
	"github.com/thehackersbrain/berserk/internal/installer"
)

const catalogRepo = "https://github.com/berserkarch/berserk-repo.git"

var syncCmd = &cobra.Command{
	Use:   "sync",
	Short: "Sync tools catalog (clone if absent, pull if present)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return syncCatalog()
	},
}

// syncCatalog brings the catalog in defaultConfigDir up to date. It belongs to
// root, so sudo is needed, but only when there's something new.
func syncCatalog() error {
	_, err := os.Stat(defaultConfigDir)
	if errors.Is(err, fs.ErrNotExist) {
		printProgress("Getting the tools catalog...")
		return catalogGit("clone", catalogRepo, defaultConfigDir)
	}
	if err != nil {
		return fmt.Errorf("checking %s: %w", defaultConfigDir, err)
	}

	latest, err := installer.LastCommit(catalogRepo, "HEAD")
	if err != nil {
		return err
	}
	if out, err := readCatalogGit("rev-parse", "HEAD").Output(); err == nil && strings.TrimSpace(string(out)) == latest {
		printOK("The tools catalog is up to date")
		return nil
	}
	printProgress("Updating the tools catalog...")
	err = catalogGit("-C", defaultConfigDir, "pull", "--ff-only")
	var exit *exec.ExitError
	if err != nil && errors.As(readCatalogGit("diff", "--quiet", "HEAD", "--", "config.yaml").Run(), &exit) && exit.ExitCode() == 1 {
		return fmt.Errorf("%w\n\t%s/config.yaml was edited, which can keep git from updating it.\n\tMove your settings to %s, then run\n\t%s", err,
			defaultConfigDir, userConfigDisplay, pterm.Green("sudo git -C "+defaultConfigDir+" checkout -- config.yaml"))
	}
	return err
}

// catalogGit runs git as root. git explains its failures itself.
func catalogGit(args ...string) error {
	c := installer.Command("sudo", append([]string{"git"}, args...)...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("git: %w", err)
	}
	return nil
}

// readCatalogGit looks at the catalog's repo as the user, which git refuses for
// somebody else's repo unless it's told to.
func readCatalogGit(args ...string) *exec.Cmd {
	return exec.Command("git", append([]string{"-c", "safe.directory=" + defaultConfigDir, "-C", defaultConfigDir}, args...)...)
}

func init() {
	rootCmd.AddCommand(syncCmd)
}
