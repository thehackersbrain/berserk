package cmd

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/pterm/pterm"
	"github.com/spf13/cobra"
	"github.com/thehackersbrain/berserk/internal/installer"
	"github.com/thehackersbrain/berserk/internal/registry"
	"github.com/thehackersbrain/berserk/internal/state"
)

var (
	updateProfile string
	updateDryRun  bool
	updateBackend string
	updateTools   bool
	updateNoAUR   bool
)

var validUpdateBackends = map[string]bool{
	"pipx": true, "cargo": true, "npm": true, "go": true, "gem": true, "git": true,
}

var updateCmd = &cobra.Command{
	Use:   "update [tool...]",
	Short: "Update the whole system and your tools",
	Long: `Without arguments, update everything:

  1. show Arch and Berserk Arch news since the last update
  2. sudo pacman -Syu
  3. AUR packages, through paru (always asks, even with --yes)
  4. tools installed by berserk (pipx, cargo, npm, go, gem, git)

--tools runs only the last step. With tool names, --profile or --backend, only
those tools are updated.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if updateBackend != "" && !validUpdateBackends[updateBackend] {
			return usageErrorf("unknown backend %q (expected one of: pipx, cargo, npm, go, gem, git)", updateBackend)
		}
		// --backend only narrows the all-backends sweep; combining it with
		// explicit tool names or --profile is a category error, not a
		// silent no-op.
		if updateBackend != "" && (len(args) > 0 || updateProfile != "") {
			return usageErrorf("--backend only applies to the no-arg update sweep; drop it when passing tool names or --profile")
		}
		// --profile and positional args also conflict — silently picking
		// one over the other would mask user intent.
		if updateProfile != "" && len(args) > 0 {
			return usageErrorf("--profile and explicit tool names are mutually exclusive")
		}

		selected := len(args) > 0 || updateProfile != "" || updateBackend != ""
		if selected && (updateTools || updateNoAUR) {
			return usageErrorf("--tools and --no-aur only apply to the full update")
		}

		// The full update only needs the catalog for its last step, and may
		// well bring the berserk that can read it.
		reg, opts, catalogErr := loadContext()
		if catalogErr != nil && (selected || updateTools) {
			return catalogErr
		}
		opts.DryRun = updateDryRun

		var failed atomic.Int32

		switch {
		case len(args) > 0:
			// Resolve every name up front so a typo on one tool doesn't strand
			// the user mid-batch — same UX as install.
			var tools []registry.Tool
			var unknown []string
			for _, name := range args {
				t, ok := reg.FindTool(name)
				if !ok {
					unknown = append(unknown, name)
					continue
				}
				tools = append(tools, *t)
			}
			if len(unknown) > 0 {
				return fmt.Errorf("unknown tool(s): %s", strings.Join(unknown, ", "))
			}
			// Parity with install + the --profile branch: honor parallel.
			failed.Store(updateAll(tools, opts, reg.Config.Parallel, updateState(opts)))
		case updateProfile != "":
			tools, err := reg.ToolsForProfile(updateProfile)
			if err != nil {
				return err
			}
			failed.Store(updateAll(tools, opts, reg.Config.Parallel, updateState(opts)))
		default:
			if updateBackend == "" && !updateTools {
				// A failed or cancelled system update stops here: AUR
				// packages must be built against an up-to-date system.
				ok, err := updateSystem(opts)
				if err != nil {
					return err
				}
				if !ok {
					printInfo("Nothing was updated.")
					return nil
				}
				if !updateNoAUR {
					if err := updateAUR(opts.DryRun); err != nil {
						printWarn("AUR updates: %v", err)
						failed.Add(1)
					}
				}
			}
			if errors.Is(catalogErr, registry.ErrBerserkTooOld) {
				return fmt.Errorf("the tools weren't updated: %w\n\tif that just happened, run %s", catalogErr, pterm.Green("berserk update --tools"))
			}
			if catalogErr != nil {
				return fmt.Errorf("the tools weren't updated: %w", catalogErr)
			}
			if !opts.DryRun {
				printProgress("Updating tools...")
			}
			failed.Add(updateAllBackends(reg, opts, updateBackend))
		}

		if n := failed.Load(); n > 0 {
			return fmt.Errorf("%d update(s) failed", n)
		}
		return nil
	},
}

func updateAllBackends(reg *registry.Registry, opts installer.Options, only string) int32 {
	type backendFn struct {
		name string
		fn   func() error
	}

	want := func(name string) bool {
		return only == "" || only == name
	}

	// Dry-run path is a pure-print operation — listing what would happen
	// per backend. We do this first so we don't have to plumb opts.DryRun
	// through every goroutine below.
	if opts.DryRun {
		return dryRunUpdateAllBackends(reg, want)
	}

	// Load state once, before any goroutine launches. Putting it here
	// avoids a future race if a pipx/cargo/npm goroutine later grows
	// state-reading logic, and lets us hold printMu around the warning.
	st := loadStateOrWarn()

	if want("npm") { // the only one here that may need root
		askForSudo(slices.DeleteFunc(slices.Clone(reg.Tools), func(t registry.Tool) bool {
			return t.Installer != "npm"
		}), opts, st)
	}

	var (
		wg     sync.WaitGroup
		failed atomic.Int32
	)

	// Before anything else touches these tools.
	old := withoutDetails(reg, st, want)
	filled := map[string]bool{}
	if len(old) > 0 {
		names := make([]string, len(old))
		for i, t := range old {
			names[i] = t.Name
			filled[t.Name] = true
		}
		printInfo("Installing these again, once, to record exactly what's installed: %s", strings.Join(names, ", "))
		failed.Add(updateAll(old, opts, reg.Config.Parallel, st))
	}

	// refresh updates the state after a tool was updated.
	refresh := func(t registry.Tool, err error) error {
		if err != nil || !installedByBerserk(t, st) {
			return err
		}
		entry, err := installer.Inspect(t, opts)
		if err != nil {
			return fmt.Errorf("updated, but berserk can't find it: %w", err)
		}
		record(t, entry, st)
		return nil
	}

	for _, b := range []backendFn{
		{"pipx", installer.UpdatePipx},
		{"cargo", installer.UpdateCargo},
	} {
		if !want(b.name) {
			continue
		}
		wg.Add(1)
		go func(b backendFn) {
			defer wg.Done()
			printMu.Lock()
			printProgress("Updating %s packages...", b.name)
			printMu.Unlock()
			err := b.fn()
			for _, t := range reg.Tools {
				if t.Installer == b.name && !filled[t.Name] && err == nil {
					err = refresh(t, nil)
				}
			}
			if err != nil {
				failed.Add(1)
				printMu.Lock()
				printWarn("%s update: %v", b.name, err)
				printMu.Unlock()
			} else {
				printMu.Lock()
				printOK("%s updated", b.name)
				printMu.Unlock()
			}
		}(b)
	}

	if want("npm") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, t := range reg.Tools {
				// One by one and only ours: `npm update -g` would take
				// pacman's npm packages along.
				if t.Installer != "npm" || !installedByBerserk(t, st) || filled[t.Name] {
					continue
				}
				printMu.Lock()
				printProgress("Updating npm tool: %s", t.Name)
				printMu.Unlock()
				if err := refresh(t, installer.Npm(t, true)); err != nil {
					failed.Add(1)
					printMu.Lock()
					printWarn("npm update %s: %v", t.Name, err)
					printMu.Unlock()
				}
			}
		}()
	}

	if want("go") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, t := range reg.Tools {
				if t.Installer != "go" {
					continue
				}
				if st != nil && !st.Has(t.Name) || filled[t.Name] {
					continue
				}
				printMu.Lock()
				printProgress("Updating go tool: %s", t.Name)
				printMu.Unlock()
				if err := refresh(t, installer.Go(t)); err != nil {
					failed.Add(1)
					printMu.Lock()
					printWarn("go update %s: %v", t.Name, err)
					printMu.Unlock()
				}
			}
		}()
	}

	if want("gem") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, t := range reg.Tools {
				if t.Installer != "gem" {
					continue
				}
				if st != nil && !st.Has(t.Name) || filled[t.Name] {
					continue
				}
				printMu.Lock()
				printProgress("Updating gem: %s", t.Name)
				printMu.Unlock()
				if err := refresh(t, installer.GemUpgrade(t)); err != nil {
					failed.Add(1)
					printMu.Lock()
					printWarn("gem update %s: %v", t.Name, err)
					printMu.Unlock()
				}
			}
		}()
	}

	if want("git") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, t := range reg.Tools {
				if t.Installer != "git" {
					continue
				}
				if st != nil && !st.Has(t.Name) || filled[t.Name] {
					continue
				}
				printMu.Lock()
				printProgress("Updating git repo: %s", t.Name)
				printMu.Unlock()
				if err := refresh(t, installer.GitPull(t)); err != nil {
					failed.Add(1)
					printMu.Lock()
					printWarn("git update %s: %v", t.Name, err)
					printMu.Unlock()
				}
			}
		}()
	}

	wg.Wait()

	n := failed.Load()
	if n == 0 {
		printOK("All backends updated")
	} else {
		printWarn("Backend updates finished with %d failure(s)", n)
	}
	return n
}

// withoutDetails returns the tools that berserk 0.6 or older installed: it
// recorded only the installer.
func withoutDetails(reg *registry.Registry, st *state.State, want func(string) bool) []registry.Tool {
	if st == nil {
		return nil
	}
	var old []registry.Tool
	for _, t := range reg.Tools {
		if e, ok := st.Entry(t.Name); ok && e.Installer == t.Installer && e.Updated.IsZero() && want(t.Installer) {
			old = append(old, t)
		}
	}
	return old
}

// dryRunUpdateAllBackends prints the work the no-arg sweep WOULD do
// without touching any pkg manager or running any goroutine. The bug it
// closes: previously the sweep ignored opts.DryRun entirely and called
// pipx upgrade-all, cargo install-update -a, npm install -g, etc.
// regardless — an extremely surprising "dry-run".
func dryRunUpdateAllBackends(reg *registry.Registry, want func(string) bool) int32 {
	st := loadStateOrWarn()
	for _, t := range withoutDetails(reg, st, want) {
		fmt.Printf("[dry-run] would install %s again, once, to record exactly what's installed\n", t.Name)
	}
	if want("pipx") {
		fmt.Println("[dry-run] would run: pipx upgrade-all")
	}
	if want("cargo") {
		fmt.Println("[dry-run] would run: cargo install-update -a")
	}
	if want("npm") {
		for _, t := range reg.Tools {
			if t.Installer == "npm" && installedByBerserk(t, st) {
				fmt.Printf("[dry-run] would update npm tool: %s\n", t.Name)
			}
		}
	}
	if want("go") {
		for _, t := range reg.Tools {
			if t.Installer != "go" {
				continue
			}
			if st != nil && !st.Has(t.Name) {
				continue
			}
			fmt.Printf("[dry-run] would update go tool: %s\n", t.Name)
		}
	}
	if want("gem") {
		for _, t := range reg.Tools {
			if t.Installer != "gem" {
				continue
			}
			if st != nil && !st.Has(t.Name) {
				continue
			}
			fmt.Printf("[dry-run] would update gem: %s\n", t.Name)
		}
	}
	if want("git") {
		for _, t := range reg.Tools {
			if t.Installer != "git" {
				continue
			}
			if st != nil && !st.Has(t.Name) {
				continue
			}
			fmt.Printf("[dry-run] would run: git pull --ff-only in /opt/berserk/%s\n", t.Name)
		}
	}
	return 0
}

// updateState loads the state for an update; a dry run doesn't need it.
func updateState(opts installer.Options) *state.State {
	if opts.DryRun {
		return nil
	}
	return loadStateOrWarn()
}

// updateAll updates each tool on its own, and refreshes what the state has on
// the ones berserk installed.
func updateAll(tools []registry.Tool, opts installer.Options, parallel bool, st *state.State) int32 {
	var failed atomic.Int32

	if !opts.DryRun {
		askForSudo(tools, opts, st)
	}

	doOne := func(t registry.Tool) {
		opts := opts // each tool its own, they may run in parallel
		opts.Installed = installedByBerserk(t, st)
		// On dry-run, installer.Update prints its own "[dry-run] would
		// update X via Y" line. Wrapping it in "Updating..." +
		// "X updated" would falsely imply the tool actually changed.
		if !opts.DryRun {
			printMu.Lock()
			printProgress("Updating %s...", t.Name)
			printMu.Unlock()
		}
		entry, err := installer.Update(t, opts)
		if err == nil && !opts.DryRun {
			err = checkBins(t, opts)
		}
		if err != nil {
			failed.Add(1)
			printMu.Lock()
			printErr("%s: %v", t.Name, err)
			printMu.Unlock()
			return
		}
		if opts.DryRun {
			return
		}
		if opts.Installed {
			record(t, entry, st)
		}
		printMu.Lock()
		printOK("%s updated", t.Name)
		printMu.Unlock()
	}

	if !parallel {
		for _, t := range tools {
			doOne(t)
		}
		return failed.Load()
	}

	var wg sync.WaitGroup
	for _, t := range tools {
		wg.Add(1)
		go func(tool registry.Tool) {
			defer wg.Done()
			doOne(tool)
		}(t)
	}
	wg.Wait()
	return failed.Load()
}

func init() {
	updateCmd.Flags().StringVarP(&updateProfile, "profile", "p", "", "update all tools in a profile")
	updateCmd.Flags().StringVarP(&updateBackend, "backend", "b", "", "only update a specific backend (pipx, cargo, npm, go, gem, git)")
	updateCmd.Flags().BoolVar(&updateTools, "tools", false, "only update tools installed by berserk, not the system")
	updateCmd.Flags().BoolVar(&updateNoAUR, "no-aur", false, "leave AUR packages out of the full update")
	updateCmd.Flags().BoolVar(&updateDryRun, "dry-run", false, "show what would be updated without doing it")
	rootCmd.AddCommand(updateCmd)
}
