package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/thehackersbrain/berserk/internal/defaults"
	"github.com/thehackersbrain/berserk/internal/state"
)

// refreshConfigsCmd is run at login by berserk-refresh-configs.service, a
// systemd user service from the berserk package. Hidden: nobody needs to type it.
var refreshConfigsCmd = &cobra.Command{
	Use:    "refresh-configs",
	Short:  "Update unedited copies of system config defaults in your home",
	Hidden: true,
	Args:   cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if runningAsRoot() {
			return fmt.Errorf("refresh-configs works on the home of the user running it; don't run it as root")
		}
		configHome, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		statePath, err := state.Path()
		if err != nil {
			return err
		}
		updated, err := defaults.Refresh(defaults.Files, configHome, filepath.Join(filepath.Dir(statePath), "defaults.yaml"))
		for _, f := range updated {
			printOK("updated %s to the new system default", f)
		}
		return err
	},
}

func init() {
	rootCmd.AddCommand(refreshConfigsCmd)
}
