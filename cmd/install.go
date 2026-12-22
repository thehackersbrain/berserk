package cmd

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/spf13/cobra"
	"github.com/thehackersbrain/berserk/internal/conflict"
	"github.com/thehackersbrain/berserk/internal/installer"
	"github.com/thehackersbrain/berserk/internal/registry"
	"github.com/thehackersbrain/berserk/internal/state"
)

var (
	installProfile    string
	installCategories []string
	installAll        bool
	installDryRun     bool
)

// installItem wraps a tool with provenance: registry hits flow through
// the normal installer + state-tracking path, while fallback hits go
// through the system pkg mgr and stay outside berserk's state file.
type installItem struct {
	tool     registry.Tool
	fallback bool
}

var installCmd = &cobra.Command{
	Use:   "install [tool...]",
	Short: "Install one or more tools",
	RunE: func(cmd *cobra.Command, args []string) error {
		// --all, --profile and --category are already mutually exclusive via cobra.
		// Catch the orthogonal case: positional args alongside either
		// flag silently dropped the args before, which masked user
		// intent.
		if installAll && len(args) > 0 {
			return fmt.Errorf("--all takes no positional args; drop the tool names")
		}
		if installProfile != "" && len(args) > 0 {
			return fmt.Errorf("--profile takes no positional args; drop the tool names")
		}
		if len(installCategories) > 0 && len(args) > 0 {
			return fmt.Errorf("--category takes no positional args; drop the tool names")
		}

		reg, opts, err := loadContext()
		if err != nil {
			return err
		}
		opts.DryRun = installDryRun

		var items []installItem

		switch {
		case installAll:
			items = toItems(reg.Tools)
		case installProfile != "":
			tools, err := reg.ToolsForProfile(installProfile)
			if err != nil {
				return err
			}
			items = toItems(tools)
		case len(installCategories) > 0:
			cats := normalizeCategories(installCategories)
			if len(cats) == 0 {
				return fmt.Errorf("--category needs at least one category name")
			}
			if unknown := reg.UnknownCategories(cats); len(unknown) > 0 {
				return fmt.Errorf("unknown category/categories: %s — see `berserk list -c`", strings.Join(unknown, ", "))
			}
			var empty []string
			for _, c := range cats {
				if len(reg.ToolsForCategories([]string{c})) == 0 {
					empty = append(empty, c)
				}
			}
			if len(empty) == len(cats) {
				return fmt.Errorf("no installable tools in category/categories: %s (a category may only tag Docker containers — see `berserk search --category <name>`)", strings.Join(empty, ", "))
			}
			if len(empty) > 0 {
				printInfo("No tools in category/categories: %s", strings.Join(empty, ", "))
			}
			items = toItems(reg.ToolsForCategories(cats))
		case len(args) > 0:
			items = resolveInstallArgs(args, reg)
		default:
			return fmt.Errorf("no tools specified — pass tool names, --profile, --category, or --all")
		}

		// Real installs need a state handle so we can record successes;
		// dry-run skips it because nothing is actually getting installed.
		var st *state.State
		if !opts.DryRun {
			st, err = state.Load()
			if err != nil {
				return fmt.Errorf("loading install state: %w", err)
			}
		}

		return runInstalls(items, opts, reg.Config.Parallel, st)
	},
}

// resolveInstallArgs maps user-provided names to install items, falling back
// to pacman for names absent from the registry.
func resolveInstallArgs(args []string, reg *registry.Registry) []installItem {
	var items []installItem
	for _, name := range args {
		if t, ok := reg.FindTool(name); ok {
			items = append(items, installItem{tool: *t})
			continue
		}
		printInfo("%s not found in Berserk Registry", name)
		printInfo("Falling back to pacman backend")
		items = append(items, installItem{
			tool:     registry.Tool{Name: name, Installer: "system"},
			fallback: true,
		})
	}
	return items
}

func toItems(tools []registry.Tool) []installItem {
	items := make([]installItem, len(tools))
	for i, t := range tools {
		items[i] = installItem{tool: t}
	}
	return items
}

func runInstalls(items []installItem, opts installer.Options, parallel bool, st *state.State) error {
	if !opts.DryRun {
		installer.SudoKeepAlive()
	}

	// Cache "is this tool already managed by some other package manager?"
	// once instead of spawning N×M subprocesses inside installOne.
	snap := conflict.LoadInstalled()

	var failed atomic.Int32

	doOne := func(it installItem) {
		if err := installOne(it, opts, st, snap); err != nil {
			printMu.Lock()
			printErr("%s: %v", it.tool.Name, err)
			printMu.Unlock()
			failed.Add(1)
		}
	}

	if !parallel || len(items) == 1 {
		for _, it := range items {
			doOne(it)
		}
	} else {
		var wg sync.WaitGroup
		for _, it := range items {
			wg.Add(1)
			go func(item installItem) {
				defer wg.Done()
				doOne(item)
			}(it)
		}
		wg.Wait()
	}

	if n := failed.Load(); n > 0 {
		return fmt.Errorf("%d tool(s) failed to install", n)
	}
	return nil
}

func installOne(it installItem, opts installer.Options, st *state.State, snap conflict.Snapshot) error {
	t := it.tool

	// Conflict snapshot is meaningful only for berserk-managed installs:
	// "X is already installed via cargo, so don't overwrite via pipx" makes
	// no sense for a system-fallback that explicitly asked for the system
	// pkg mgr. Skip the warning for fallbacks.
	if !it.fallback {
		if c := snap.Check(t.Name); c != "" {
			printMu.Lock()
			printWarn("%s already installed via %s", t.Name, c)
			printWarn("Use 'berserk remove %s' first if you want berserk to manage it", t.Name)
			printMu.Unlock()
		}
	}

	// On dry-run, installer.Install prints its own "[dry-run] would install"
	// line — emitting "Installing..." and "X installed" around it would
	// falsely imply the tool actually got installed.
	if !opts.DryRun {
		printMu.Lock()
		if it.fallback {
			printInfo("Installing %s (system fallback)...", t.Name)
		} else {
			printInfo("Installing %s (%s)...", t.Name, t.Installer)
		}
		printMu.Unlock()
	}

	if err := installer.Install(t, opts); err != nil {
		return err
	}

	if opts.DryRun {
		return nil
	}

	// State only tracks registry-managed installs. Fallback tools are
	// ad-hoc system pkgs the user asked for by name; recording them would
	// imply berserk owns their lifecycle, which it deliberately doesn't.
	if !it.fallback && st != nil {
		if err := st.Add(t); err != nil {
			printMu.Lock()
			printWarn("%s: installed, but recording state failed: %v", t.Name, err)
			printMu.Unlock()
		}
	}

	printMu.Lock()
	printOK("%s installed", t.Name)
	printMu.Unlock()
	return nil
}

// normalizeCategories trims each --category value and drops empty ones:
// pflag splits "web, recon" into "web" and " recon".
func normalizeCategories(in []string) []string {
	var out []string
	for _, c := range in {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, c)
		}
	}
	return out
}

func init() {
	installCmd.Flags().StringVarP(&installProfile, "profile", "p", "", "install all tools in a profile")
	installCmd.Flags().StringSliceVarP(&installCategories, "category", "c", nil, "install all tools in one or more categories")
	installCmd.Flags().BoolVar(&installAll, "all", false, "install all tools")
	installCmd.Flags().BoolVar(&installDryRun, "dry-run", false, "show what would be installed without doing it")
	installCmd.MarkFlagsMutuallyExclusive("all", "profile", "category")
	rootCmd.AddCommand(installCmd)
}
