package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/pterm/pterm"
	"github.com/spf13/cobra"
)

// The testing repo is opt-in. berserk-mirrorlist ships its section in
// /usr/share, and berserkarch.conf includes /etc/pacman.d/berserkarch.d/*.conf
// above [berserkarch-core]. Enabling only links the section into that
// directory, so no package-owned file is edited and updates keep arriving.
const (
	testingRepo   = "berserkarch-testing"
	stableRepo    = "berserkarch-core"
	testingStanza = "/usr/share/berserk-mirrorlist/testing.conf"
	testingLink   = "/etc/pacman.d/berserkarch.d/testing.conf"
)

var testingDryRun bool

var testingCmd = &cobra.Command{
	Use:   "testing",
	Short: "Turn the Berserk Arch testing repo on or off",
	Long: `Turn the Berserk Arch testing repo (berserkarch-testing) on or off.

It holds new versions of Berserk Arch packages before they reach everyone.
They can break: use it on a machine or VM you can afford to repair.

Without a subcommand, shows whether it's on. Changes run through sudo.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true
		return systemTesting().status()
	},
}

func init() {
	enable := &cobra.Command{
		Use:   "enable",
		Short: "Get Berserk Arch packages from the testing repo first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			return systemTesting().enable()
		},
	}
	disable := &cobra.Command{
		Use:   "disable",
		Short: "Go back to the stable repos only",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			return systemTesting().disable()
		},
	}
	for _, c := range []*cobra.Command{enable, disable} {
		c.Flags().BoolVarP(&testingDryRun, "dry-run", "n", false, "print the commands instead of running them")
		testingCmd.AddCommand(c)
	}
	rootCmd.AddCommand(testingCmd)
}

// testingChannel holds the paths and system calls, so tests can replace them.
type testingChannel struct {
	stanza, link string
	dryRun       bool
	repos        func() ([]string, error)
	run          func(name string, args ...string) error
}

func systemTesting() testingChannel {
	return testingChannel{
		stanza: testingStanza,
		link:   testingLink,
		dryRun: testingDryRun,
		repos:  pacmanRepos,
		run:    fixRunner{dryRun: testingDryRun}.run,
	}
}

// pacmanRepos lists the configured repos in the order pacman searches them.
func pacmanRepos() ([]string, error) {
	out, err := exec.Command("pacman-conf", "--repo-list").Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return nil, fmt.Errorf("pacman can't read its config: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("pacman-conf: %w", err)
	}
	return strings.Fields(string(out)), nil
}

// testingOrder reports whether the testing repo is configured, and whether it
// comes before core. After core, its packages would never be picked.
func testingOrder(repos []string) (on, first bool) {
	t, c := slices.Index(repos, testingRepo), slices.Index(repos, stableRepo)
	return t >= 0, t >= 0 && (c < 0 || t < c)
}

func (t testingChannel) status() error {
	repos, err := t.repos()
	if err != nil {
		return err
	}
	switch on, first := testingOrder(repos); {
	case !on:
		pterm.Info.Println("the testing repo is off; turn it on with: berserk testing enable")
	case !first:
		pterm.Warning.Printfln("the testing repo is on but comes after %s, so pacman ignores its versions", stableRepo)
	default:
		pterm.Info.Println("the testing repo is on; turn it off with: berserk testing disable")
	}
	return nil
}

func (t testingChannel) enable() error {
	repos, err := t.repos()
	if err != nil {
		return err
	}
	if on, first := testingOrder(repos); on {
		if !first {
			return fmt.Errorf("%s is already configured, but after %s; move it above in /etc/pacman.conf", testingRepo, stableRepo)
		}
		pterm.Success.Println("the testing repo is already on")
		return nil
	}
	if _, err := os.Stat(t.stanza); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%s is missing: update berserk-mirrorlist first, with sudo pacman -Syu", t.stanza)
		}
		return err
	}
	if err := t.run("sudo", "ln", "-sfn", t.stanza, t.link); err != nil {
		return err
	}
	if t.dryRun {
		return nil
	}

	// The link does nothing if berserkarch.conf was edited and kept, or isn't
	// included at all. Don't leave it behind claiming otherwise.
	repos, err = t.repos()
	if err == nil {
		if _, first := testingOrder(repos); !first {
			err = errors.New("pacman doesn't pick it up: /etc/pacman.d/berserkarch.conf must be included by /etc/pacman.conf " +
				"and have its berserkarch.d Include line (look for a berserkarch.conf.pacnew)")
		}
	}
	if err != nil {
		if rmErr := t.run("sudo", "rm", "-f", t.link); rmErr != nil {
			return errors.Join(err, rmErr)
		}
		return fmt.Errorf("testing repo not enabled: %w", err)
	}
	pterm.Success.Println("the testing repo is on")
	pterm.Println("  get its packages with: sudo pacman -Syu")
	return nil
}

// disable doesn't read pacman's config first: if the link dangles, pacman
// can't read it either, and removing the link is the repair.
func (t testingChannel) disable() error {
	_, err := os.Lstat(t.link)
	linked := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if linked {
		if err := t.run("sudo", "rm", "-f", t.link); err != nil {
			return err
		}
		if t.dryRun {
			return nil
		}
	}
	repos, err := t.repos()
	if err != nil {
		return err
	}
	if on, _ := testingOrder(repos); on {
		return fmt.Errorf("%s is also set by hand in pacman's config; remove that section to turn it off", testingRepo)
	}
	if !linked {
		pterm.Success.Println("the testing repo is already off")
		return nil
	}
	pterm.Success.Println("the testing repo is off")
	pterm.Println("  packages you got from it stay until stable catches up. To go back to the")
	pterm.Println("  stable versions now: sudo pacman -Syuu (it downgrades every package that's")
	pterm.Println("  newer than its repo's version, so read the list first)")
	return nil
}
