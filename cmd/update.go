package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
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
	"binary": true, "custom": true,
}

var updateCmd = &cobra.Command{
	Use:   "update [tool...]",
	Short: "Update the whole system and your tools",
	Long: `Without arguments, update everything:

  1. show Arch and Berserk Arch news since the last update
  2. sudo pacman -Syu
  3. AUR packages, through paru (always asks, even with --yes)
  4. the tools catalog, as with berserk sync
  5. tools installed by berserk. Custom ones only when their catalog entry says
     where to look for a new version; the others are listed.

--tools runs only the last two steps. With tool names, --profile or --backend, only
those tools are updated.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if updateBackend != "" && !validUpdateBackends[updateBackend] {
			return usageErrorf("unknown backend %q (expected one of: pipx, cargo, npm, go, gem, git, binary, custom)", updateBackend)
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
		if catalogErr != nil && selected {
			return catalogErr
		}
		opts.DryRun = updateDryRun

		// Without the state there's no telling what's installed.
		st, stErr := state.Load()
		if stErr != nil {
			stErr = fmt.Errorf("can't tell which tools are installed: %w", stErr)
			if selected || updateTools {
				return stErr
			}
		}

		asChosen(reg, st)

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
				if !slices.ContainsFunc(tools, func(have registry.Tool) bool { return have.Name == t.Name }) {
					tools = append(tools, *t)
				}
			}
			if len(unknown) > 0 {
				return fmt.Errorf("unknown tool(s): %s", strings.Join(unknown, ", "))
			}
			_, missing, err := splitInstalled(tools, st)
			if err != nil {
				return err
			}
			if len(missing) > 0 {
				return fmt.Errorf("not installed: %s\n\tto install, run %s", strings.Join(missing, ", "), pterm.Green("berserk install "+strings.Join(missing, " ")))
			}
			// Parity with install + the --profile branch: honor parallel.
			failed.Store(updateAll(tools, opts, reg.Config.Parallel, st))
		case updateProfile != "":
			tools, err := reg.ToolsForProfile(updateProfile)
			if err != nil {
				return err
			}
			tools, missing, err := splitInstalled(tools, st)
			if err != nil {
				return err
			}
			if len(tools) == 0 {
				printInfo("Nothing from profile %s is installed", updateProfile)
				return nil
			}
			if len(missing) > 0 {
				printInfo("Not installed, skipped: %s", strings.Join(missing, ", "))
			}
			failed.Store(updateAll(tools, opts, reg.Config.Parallel, st))
		default:
			if !selected && !updateTools {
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
				if exe, ok := newerSelf(); ok && !opts.DryRun {
					return goOnWith(exe, failed.Load())
				}
			}
			// The catalog may just have been fixed, or have new entries. One
			// given with --config is up to the user.
			if !selected && configDir() == defaultConfigDir {
				if updateDryRun {
					fmt.Println("[dry-run] would update the tools catalog")
				} else {
					if err := syncCatalog(); err != nil {
						printWarn("The tools catalog wasn't updated, carrying on with the one that's there: %v", err)
					}
					reg, opts, catalogErr = loadContext()
					asChosen(reg, st)
				}
			}
			if errors.Is(catalogErr, registry.ErrBerserkTooOld) {
				return fmt.Errorf("the tools weren't updated: %w\n\tif that just happened, run %s", catalogErr, pterm.Green("berserk update --tools"))
			}
			if catalogErr != nil {
				return fmt.Errorf("the tools weren't updated: %w", catalogErr)
			}
			if stErr != nil {
				return fmt.Errorf("the tools weren't updated: %w", stErr)
			}
			if !opts.DryRun {
				printProgress("Updating tools...")
			}
			failed.Add(updateAllBackends(reg, opts, updateBackend, st))
		}

		if n := failed.Load(); n > 0 {
			return fmt.Errorf("%d update(s) failed", n)
		}
		return nil
	},
}

// newerSelf reports whether berserk's own file was replaced since it started,
// and where it is.
func newerSelf() (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	running, err := os.Stat("/proc/self/exe") // works for a deleted file too
	if err != nil {
		return "", false
	}
	now, err := os.Stat(exe)
	return exe, err == nil && !os.SameFile(running, now)
}

// goOnWith leaves the rest of the full update to the berserk that pacman just
// installed: the catalog it's about to get may be made for that one. It only
// uses flags every version has.
func goOnWith(exe string, failed int32) error {
	printInfo("berserk itself was updated; the new version does the rest")
	args := []string{"update", "--tools"}
	if configDir() != defaultConfigDir {
		args = append(args, "--config", configDir())
	}
	if yes, _ := rootCmd.PersistentFlags().GetBool("yes"); yes {
		args = append(args, "--yes")
	}
	c := exec.Command(exe, args...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := c.Run()
	if err != nil {
		return fmt.Errorf("updating the tools with the new berserk: %w", err)
	}
	if failed > 0 {
		return fmt.Errorf("%d update(s) failed", failed)
	}
	return nil
}

// splitInstalled separates the tools that are installed from the names of those
// that aren't. For pacman's it doesn't matter who installed them.
func splitInstalled(tools []registry.Tool, st *state.State) (installed []registry.Tool, missing []string, err error) {
	for _, t := range tools {
		has := st.Has(t.Name)
		if t.Installer == "system" && !installer.Moving(recordedFor(t, st), t) {
			if has, err = installer.PacmanHasTool(t); err != nil {
				return nil, nil, err
			}
		}
		if has {
			installed = append(installed, t)
		} else {
			missing = append(missing, t.Name)
		}
	}
	return installed, missing, nil
}

func updateAllBackends(reg *registry.Registry, opts installer.Options, only string, st *state.State) int32 {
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
		return dryRunUpdateAllBackends(reg, want, only == "", st)
	}

	var (
		wg     sync.WaitGroup
		failed atomic.Int32
	)

	updates, n := findUpdates(reg, want, st)
	failed.Add(n)
	var outdated, outdatedPipx []registry.Tool
	for _, u := range updates {
		if u.tool.Installer == "pipx" {
			outdatedPipx = append(outdatedPipx, u.tool)
		} else {
			outdated = append(outdated, u.tool)
		}
	}

	moved := toMove(reg, st, want)

	// All that may need root, before the backends run at the same time.
	mayNeedRoot := slices.Concat(moved, outdated, outdatedPipx)
	for _, t := range reg.Tools {
		if want(t.Installer) && installedByBerserk(t, st) && installer.NeedsRootToLink(t, recordedFor(t, st)) {
			mayNeedRoot = append(mayNeedRoot, t)
		}
		if e := recordedFor(t, st); want(t.Installer) && (installer.LacksMenu(t, e) || installer.EnvChanged(t, e)) {
			mayNeedRoot = append(mayNeedRoot, t)
		}
		if t.Installer == "npm" && want("npm") {
			mayNeedRoot = append(mayNeedRoot, t)
		}
	}
	askForSudo(mayNeedRoot, opts, st)

	// Before anything else touches these tools. For pacman's there's nothing to
	// find out, so the system isn't updated for them.
	var old []registry.Tool
	for _, t := range withoutDetails(reg, st, want) {
		if t.Installer != "system" {
			old = append(old, t)
		} else if entry, err := installer.Inspect(t, opts); err == nil {
			record(t, entry, st)
		}
	}
	filled := map[string]bool{} // done here, so not again below
	if len(moved) > 0 {
		names := make([]string, len(moved))
		for i, t := range moved {
			names[i] = fmt.Sprintf("%s (%s to %s)", t.Name, installer.RecordedMethod(recordedFor(t, st)), installer.Method(t))
			filled[t.Name] = true
		}
		printInfo("The catalog installs these another way now: %s", strings.Join(names, ", "))
		failed.Add(updateAll(moved, opts, reg.Config.Parallel, st))
	}
	if len(old) > 0 {
		names := make([]string, len(old))
		for i, t := range old {
			names[i] = t.Name
			filled[t.Name] = true
		}
		printInfo("Updating these on their own, once, to record exactly what's installed: %s", strings.Join(names, ", "))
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
		entry.Links = recordedFor(t, st).Links
		record(t, entry, st)
		return nil
	}

	for _, b := range []backendFn{
		{"pipx", func() error { return installer.UpdatePipx(pipxFromGit(reg, st)) }},
		{"cargo", func() error {
			return installer.UpdateCargo(slices.DeleteFunc(slices.Clone(reg.Tools), func(t registry.Tool) bool {
				return t.Installer != "cargo" || installer.HasUpstream(t) || !installedByBerserk(t, st) || filled[t.Name]
			}))
		}},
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
			var err error
			limited(func() { err = b.fn() })
			for _, t := range reg.Tools {
				if t.Installer == b.name && !filled[t.Name] && !installer.HasUpstream(t) && err == nil {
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
			// Not at the same time: upgrade-all looks at every venv, even at
			// those it skips.
			if b.name == "pipx" && len(outdatedPipx) > 0 {
				failed.Add(updateAll(outdatedPipx, opts, reg.Config.Parallel, st))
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
				var err error
				limited(func() { err = refresh(t, installer.Npm(t, true)) })
				if err != nil {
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
				if t.Installer != "go" || installer.HasUpstream(t) {
					continue
				}
				if !installedByBerserk(t, st) || filled[t.Name] {
					continue
				}
				printMu.Lock()
				printProgress("Updating go tool: %s", t.Name)
				printMu.Unlock()
				var err error
				limited(func() { err = refresh(t, installer.Go(t, "")) })
				if err != nil {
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
				if !installedByBerserk(t, st) || filled[t.Name] {
					continue
				}
				printMu.Lock()
				printProgress("Updating gem: %s", t.Name)
				printMu.Unlock()
				var err error
				limited(func() { err = refresh(t, installer.GemUpgrade(t)) })
				if err != nil {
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
				if t.Installer != "git" || installer.HasUpstream(t) {
					continue
				}
				if !installedByBerserk(t, st) || filled[t.Name] {
					continue
				}
				printMu.Lock()
				printProgress("Updating git repo: %s", t.Name)
				printMu.Unlock()
				var err error
				limited(func() { err = refresh(t, installer.GitPull(t)) })
				if err != nil {
					failed.Add(1)
					printMu.Lock()
					printWarn("git update %s: %v", t.Name, err)
					printMu.Unlock()
				}
			}
		}()
	}

	if len(outdated) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			failed.Add(updateAll(outdated, opts, reg.Config.Parallel, st))
		}()
	}

	wg.Wait()

	// Links for sudo, variables and menu entries, for the tools that updateAll didn't see to.
	for _, t := range slices.Concat(outdated, outdatedPipx) {
		filled[t.Name] = true
	}
	for _, t := range reg.Tools {
		if !want(t.Installer) || filled[t.Name] || !installedByBerserk(t, st) {
			continue
		}
		e := recordedFor(t, st)
		links, err := installer.LinkForRoot(t, e, e)
		if err != nil {
			failed.Add(1)
			printWarn("%s: %v", t.Name, err)
		}
		if !slices.Equal(links, e.Links) {
			e.Links = links
			record(t, e, st)
		}
		if installer.EnvChanged(t, e) {
			now, err := installer.ApplyEnv(t, e)
			if err != nil {
				failed.Add(1)
				printWarn("%s: changing its variables: %v", t.Name, err)
				continue
			}
			e = now
			record(t, e, st)
			printOK("%s starts with the catalog's new variables now", t.Name)
		}
		if installer.LacksMenu(t, e) {
			files, err := installer.AddMenu(e)
			if err != nil {
				printWarn("%s has no menu entry: %v", t.Name, err)
			} else if len(files) > 0 {
				e.Files = files
				record(t, e, st)
				printOK("%s is in the menu now", t.Name)
			}
		}
	}
	mentionSkipped(reg, want, only == "", st)

	n = failed.Load()
	if n == 0 {
		printOK("All backends updated")
	} else {
		printWarn("Backend updates finished with %d failure(s)", n)
	}
	return n
}

type toolUpdate struct {
	tool     registry.Tool
	from, to installer.Upstream
}

// pipxFromGit returns pipx's names for the tools findUpdates looks after.
func pipxFromGit(reg *registry.Registry, st *state.State) (names []string) {
	for _, t := range reg.Tools {
		if e, _ := st.Entry(t.Name); t.Installer == "pipx" && installer.HasUpstream(t) && installedByBerserk(t, st) && e.Package != "" {
			names = append(names, e.Package)
		}
	}
	return names
}

// findUpdates asks upstream which tools have something new: binaries, custom
// tools with a repo, Python and Rust tools from git, and what the user chose to
// compile.
// A tool whose commands were deleted counts too. failed is the number of tools
// it couldn't find out about.
func findUpdates(reg *registry.Registry, want func(string) bool, st *state.State) (updates []toolUpdate, failed int32) {
	var (
		wg sync.WaitGroup
		mu sync.Mutex
	)
	slots := make(chan struct{}, 8)
	for _, t := range reg.Tools {
		if !want(t.Installer) || !installedByBerserk(t, st) {
			continue
		}
		e, _ := st.Entry(t.Name)
		if e.Updated.IsZero() {
			continue // withoutDetails has it
		}
		if from, to, needed := installer.NewPython(t); needed {
			mu.Lock()
			updates = append(updates, toolUpdate{t, from, to})
			mu.Unlock()
			continue
		}
		if !installer.HasUpstream(t) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			latest, err := installer.Latest(t)
			<-slots

			mu.Lock()
			defer mu.Unlock()
			has := installer.Upstream{Commit: e.Commit}
			if latest.Commit == "" {
				has = installer.Upstream{Version: e.Version}
			}
			switch {
			case err != nil:
				failed++
				printMu.Lock()
				printWarn("%s: %v", t.Name, err)
				printMu.Unlock()
			case has != latest || slices.ContainsFunc(e.Bins, missing):
				updates = append(updates, toolUpdate{t, has, latest})
			}
		}()
	}
	wg.Wait()
	slices.SortFunc(updates, func(a, b toolUpdate) int { return strings.Compare(a.tool.Name, b.tool.Name) })
	return updates, failed
}

func missing(file string) bool {
	_, err := os.Lstat(file)
	return errors.Is(err, fs.ErrNotExist)
}

// mentionSkipped names the tools the full update can't do anything about.
func mentionSkipped(reg *registry.Registry, want func(string) bool, all bool, st *state.State) {
	var custom, gone []string
	for name := range st.Names() {
		t, ok := reg.FindTool(name)
		switch {
		case !ok:
			gone = append(gone, name)
		case t.Installer == "custom" && want("custom") && installedByBerserk(*t, st) && !installer.HasUpstream(*t):
			custom = append(custom, t.Name)
		}
	}
	slices.Sort(custom)
	slices.Sort(gone)
	if len(custom) > 0 {
		printInfo("berserk can't tell whether there's a new version of these: %s\n\tto update them anyway, run %s",
			strings.Join(custom, ", "), pterm.Green("berserk update "+strings.Join(custom, " ")))
	}
	if all && len(gone) > 0 {
		printInfo("Not in the catalog any more: %s\n\tto remove, run %s",
			strings.Join(gone, ", "), pterm.Green("berserk remove "+strings.Join(gone, " ")))
	}
}

// toMove returns the tools whose catalog entry has another installer than when
// they were installed.
func toMove(reg *registry.Registry, st *state.State, want func(string) bool) []registry.Tool {
	var tools []registry.Tool
	for _, t := range reg.Tools {
		if want(t.Installer) && installer.Moving(recordedFor(t, st), t) {
			tools = append(tools, t)
		}
	}
	return tools
}

// withoutDetails returns the tools that berserk 0.6 or older installed: it
// recorded only the installer.
func withoutDetails(reg *registry.Registry, st *state.State, want func(string) bool) []registry.Tool {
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
func dryRunUpdateAllBackends(reg *registry.Registry, want func(string) bool, all bool, st *state.State) int32 {
	for _, t := range toMove(reg, st, want) {
		fmt.Printf("[dry-run] would move %s from %s to %s\n", t.Name, installer.RecordedMethod(recordedFor(t, st)), installer.Method(t))
	}
	for _, t := range withoutDetails(reg, st, want) {
		fmt.Printf("[dry-run] would update %s on its own, once, to record exactly what's installed\n", t.Name)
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
			if t.Installer != "go" || installer.HasUpstream(t) {
				continue
			}
			if !installedByBerserk(t, st) {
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
			if !installedByBerserk(t, st) {
				continue
			}
			fmt.Printf("[dry-run] would update gem: %s\n", t.Name)
		}
	}
	if want("git") {
		for _, t := range reg.Tools {
			if t.Installer != "git" || installer.HasUpstream(t) {
				continue
			}
			if !installedByBerserk(t, st) {
				continue
			}
			fmt.Printf("[dry-run] would run: git pull --ff-only in /opt/berserk/%s\n", t.Name)
		}
	}
	updates, failed := findUpdates(reg, want, st)
	for _, u := range updates {
		fmt.Printf("[dry-run] would update %s: %s -> %s\n", u.tool.Name, u.from, u.to)
	}
	for _, t := range reg.Tools {
		if !want(t.Installer) || slices.ContainsFunc(updates, func(u toolUpdate) bool { return u.tool.Name == t.Name }) {
			continue
		}
		if installer.EnvChanged(t, recordedFor(t, st)) {
			fmt.Printf("[dry-run] would change the variables %s starts with\n", t.Name)
		}
		if installer.LacksMenu(t, recordedFor(t, st)) {
			fmt.Printf("[dry-run] would add %s to the menu\n", t.Name)
		}
	}
	mentionSkipped(reg, want, all, st)
	return failed
}

// updateAll updates each tool on its own, and refreshes what the state has on
// the ones berserk installed.
func updateAll(tools []registry.Tool, opts installer.Options, parallel bool, st *state.State) int32 {
	var failed atomic.Int32

	if !opts.DryRun {
		askForSudo(tools, opts, st)
	}

	// One system update covers every pacman tool. It goes first, because the
	// others may be built against what it brings.
	var systemErr error
	if !opts.DryRun && slices.ContainsFunc(tools, func(t registry.Tool) bool {
		return t.Installer == "system" && !installer.Moving(recordedFor(t, st), t)
	}) {
		printProgress("Updating the system...")
		systemErr = installer.SystemUpgrade(opts.AssumeYes)
	}

	doOne := func(t registry.Tool) {
		opts := opts // each tool its own, they may run in parallel
		opts.Recorded = recordedFor(t, st)
		moving := installer.Moving(opts.Recorded, t)
		// On dry-run, installer.Update prints its own "[dry-run] would
		// update X via Y" line. Wrapping it in "Updating..." +
		// "X updated" would falsely imply the tool actually changed.
		if !opts.DryRun {
			printMu.Lock()
			printProgress("Updating %s...", t.Name)
			printMu.Unlock()
		}
		var entry state.Entry
		var err error
		if t.Installer == "system" && systemErr != nil && !moving {
			err = systemErr
		} else {
			entry, err = installer.Update(t, opts)
		}
		if err == nil && !opts.DryRun {
			err = checkBins(t, opts)
		}
		if err == nil && !opts.DryRun && opts.Recorded.Installer != "" {
			err = settle(t, entry, st)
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
		printMu.Lock()
		printOK("%s updated", t.Name)
		printMu.Unlock()
	}

	inBatches(tools, parallel, func(i int) { doOne(tools[i]) })
	return failed.Load()
}

func init() {
	updateCmd.Flags().StringVarP(&updateProfile, "profile", "p", "", "update all tools in a profile")
	updateCmd.Flags().StringVarP(&updateBackend, "backend", "b", "", "only update a specific backend (pipx, cargo, npm, go, gem, git, binary, custom)")
	updateCmd.Flags().BoolVar(&updateTools, "tools", false, "only update tools installed by berserk, not the system")
	updateCmd.Flags().BoolVar(&updateNoAUR, "no-aur", false, "leave AUR packages out of the full update")
	updateCmd.Flags().BoolVar(&updateDryRun, "dry-run", false, "show what would be updated without doing it")
	rootCmd.AddCommand(updateCmd)
}
