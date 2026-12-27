package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/thehackersbrain/berserk/internal/installer"
	"github.com/thehackersbrain/berserk/internal/registry"
	"github.com/thehackersbrain/berserk/internal/state"
)

var removeDryRun bool

var removeCmd = &cobra.Command{
	Use:   "remove <tool> [tool...]",
	Short: "Remove one or more installed tools",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		reg, opts, err := loadContext()
		if err != nil {
			return err
		}

		st, err := state.Load()
		if err != nil {
			printWarn("loading install state: %v (state will not be updated)", err)
		}

		var failed int
		seen := map[string]bool{} // a tool may be named twice, or by an alias too
		for _, name := range args {
			t, recorded, ok := toRemove(name, reg, st)
			if seen[t.Name] {
				continue
			}
			seen[t.Name] = true
			if !ok {
				printInfo("%s isn't in the berserk catalog; removing it with pacman", name)
			}

			if removeDryRun {
				if !ok {
					fmt.Printf("[dry-run] would remove %s via system fallback\n", t.Name)
				} else {
					fmt.Printf("[dry-run] would remove %s (installer: %s)\n", t.Name, t.Installer)
				}
				continue
			}

			printProgress("Removing %s...", t.Name)
			err := installer.Remove(t, recorded, opts)
			gone := errors.Is(err, installer.ErrNotInstalled) && recorded.Installer != ""
			if err != nil && !gone {
				printWarn("failed to remove %s: %v", t.Name, err)
				failed++
				continue
			}

			if recorded.Installer != "" {
				if err := st.Remove(t.Name); err != nil {
					printWarn("removed %s, but updating state failed: %v", t.Name, err)
				}
			}
			if gone {
				printOK("%s was already gone; berserk no longer lists it", t.Name)
				continue
			}
			printOK("%s removed", t.Name)
		}

		if failed > 0 {
			return fmt.Errorf("%d tool(s) failed to remove", failed)
		}
		return nil
	},
}

// toRemove finds a tool by its catalog name or alias, or, when it's no longer in
// the catalog, by the name berserk recorded. Anything else is for pacman, and
// ok is false.
func toRemove(name string, reg *registry.Registry, st *state.State) (t registry.Tool, recorded state.Entry, ok bool) {
	entry := func(name string) state.Entry {
		if st == nil {
			return state.Entry{}
		}
		e, _ := st.Entry(name)
		return e
	}
	if t, ok := reg.FindTool(name); ok {
		recorded := entry(t.Name)
		if recorded.Installer != "" && recorded.Installer != t.Installer {
			return registry.Tool{Name: t.Name, Installer: recorded.Installer, RemoveSteps: t.RemoveSteps}, recorded, true
		}
		return *t, recorded, true
	}
	if e := entry(name); e.Installer != "" {
		return registry.Tool{Name: name, Installer: e.Installer}, e, true
	}
	return registry.Tool{Name: name, Installer: "system"}, state.Entry{}, false
}

func init() {
	removeCmd.Flags().BoolVar(&removeDryRun, "dry-run", false, "show what would be removed without doing it")
	rootCmd.AddCommand(removeCmd)
}
