package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

// usageError is a wrong combination of flags and arguments: the one kind of
// error a command returns that the usage text helps with.
type usageError struct{ error }

func usageErrorf(format string, a ...any) error {
	return usageError{fmt.Errorf(format, a...)}
}

// hideUsageOnFailure keeps cobra from printing the usage text after errors that
// aren't about usage. What cobra rejects itself, such as an unknown flag, never
// gets to RunE and still shows it.
func hideUsageOnFailure(cmd *cobra.Command) {
	if run := cmd.RunE; run != nil {
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			err := run(cmd, args)
			var u usageError
			cmd.SilenceUsage = !errors.As(err, &u)
			return err
		}
	}
	for _, c := range cmd.Commands() {
		hideUsageOnFailure(c)
	}
}
