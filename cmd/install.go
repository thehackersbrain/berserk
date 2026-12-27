package cmd

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/spf13/cobra"
	"github.com/thehackersbrain/berserk/internal/aur"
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
	installNoAUR      bool
	installSource     bool
)

// installItem wraps a tool with provenance: registry hits flow through
// the normal installer + state-tracking path, while fallback hits go
// through the system pkg mgr and stay outside berserk's state file.
type installItem struct {
	tool     registry.Tool
	fallback bool
	aur      *aur.Package // set when it comes from the AUR
	done     bool         // pacman has it already, see installPackages
}

var installCmd = &cobra.Command{
	Use:   "install [tool...]",
	Short: "Install one or more tools",
	Long: `Install tools from the berserk catalog.

Names that aren't in the catalog are looked up in pacman's repos, then in the
AUR. AUR packages are built by paru as your user, never as root, and always ask
first, even with --yes.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		// --all, --profile and --category are already mutually exclusive via cobra.
		// Catch the orthogonal case: positional args alongside either
		// flag silently dropped the args before, which masked user
		// intent.
		if installAll && len(args) > 0 {
			return usageErrorf("--all takes no positional args; drop the tool names")
		}
		if installProfile != "" && len(args) > 0 {
			return usageErrorf("--profile takes no positional args; drop the tool names")
		}
		if len(installCategories) > 0 && len(args) > 0 {
			return usageErrorf("--category takes no positional args; drop the tool names")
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
				return usageErrorf("--category needs at least one category name")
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
			if installSource {
				if err := canCompile(args, reg); err != nil {
					return err
				}
			}
			items, err = resolveInstallArgs(args, reg, installNoAUR)
			if err != nil {
				return err
			}
			items, err = confirmAURItems(items, installDryRun)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				return nil
			}
		default:
			return usageErrorf("no tools specified — pass tool names, --profile, --category, or --all")
		}

		if installSource {
			items = fromSource(items)
		}

		// Real installs need the state to record successes. A dry run only
		// looks at what's installed already.
		var st *state.State
		if opts.DryRun {
			st = loadStateOrWarn()
		} else {
			st, err = state.Load()
			if err != nil {
				return fmt.Errorf("loading install state: %w", err)
			}
		}

		return runInstalls(items, opts, reg.Config.Parallel, st)
	},
}

// pkgNameRE matches pacman package names, optionally as repo/name. The names
// end up on command lines, so nothing that could pass for a flag gets through.
var pkgNameRE = regexp.MustCompile(`^[A-Za-z0-9@_+][A-Za-z0-9@._+-]*(/[A-Za-z0-9@_+][A-Za-z0-9@._+-]*)?$`)

// resolveInstallArgs maps names to install items: the catalog first, then
// pacman's repos, then the AUR. Everything is looked up before anything is
// installed, so a typo doesn't strand the user halfway.
func resolveInstallArgs(args []string, reg *registry.Registry, noAUR bool) ([]installItem, error) {
	var items []installItem
	var missing []string
	seen := map[string]bool{} // a tool may be named twice, or by an alias too
	for _, name := range args {
		t, ok := reg.FindTool(name)
		if ok {
			name = t.Name
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		if ok {
			items = append(items, installItem{tool: *t})
			continue
		}
		if !pkgNameRE.MatchString(name) {
			return nil, fmt.Errorf("%q is not a valid package name", name)
		}
		ok, err := installer.InRepos(name)
		if err != nil {
			return nil, err
		}
		if !ok {
			missing = append(missing, name)
			continue
		}
		printInfo("%s isn't in the berserk catalog; installing it with pacman", name)
		items = append(items, installItem{
			tool:     registry.Tool{Name: name, Installer: "system"},
			fallback: true,
		})
	}
	if len(missing) == 0 {
		return items, nil
	}
	if noAUR {
		return nil, fmt.Errorf("not in the berserk catalog or pacman's repos: %s", strings.Join(missing, ", "))
	}

	found, err := aur.Lookup(missing)
	if err != nil {
		return nil, fmt.Errorf("not in the berserk catalog or pacman's repos: %s; %w", strings.Join(missing, ", "), err)
	}
	var unknown []string
	for _, name := range missing {
		p, ok := found[name]
		if !ok {
			unknown = append(unknown, name)
			continue
		}
		items = append(items, installItem{
			tool:     registry.Tool{Name: name, Installer: "aur"},
			fallback: true,
			aur:      &p,
		})
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("not in the berserk catalog, pacman's repos or the AUR: %s", strings.Join(unknown, ", "))
	}
	return items, nil
}

// canCompile fails for names that --source can't do anything for.
func canCompile(names []string, reg *registry.Registry) error {
	var unknown, releases []string
	for _, name := range names {
		t, ok := reg.FindTool(name)
		switch {
		case !ok:
			unknown = append(unknown, name)
		case t.Source == nil && !t.AlwaysCompiled():
			releases = append(releases, name)
		}
	}
	if len(unknown) > 0 {
		return fmt.Errorf("--source is only for tools in the catalog, which doesn't have: %s", strings.Join(unknown, ", "))
	}
	if len(releases) > 0 {
		return fmt.Errorf("the catalog doesn't say how to compile: %s\n\tto install without that, leave out --source", strings.Join(releases, ", "))
	}
	return nil
}

// fromSource picks the way that compiles a tool, for those that have one.
func fromSource(items []installItem) []installItem {
	var always, releases []string
	items = slices.Clone(items)
	for i, it := range items {
		switch {
		case it.tool.Source != nil:
			items[i].tool = it.tool.FromSource()
		case it.tool.AlwaysCompiled():
			always = append(always, it.tool.Name)
		default:
			releases = append(releases, it.tool.Name)
		}
	}
	if len(always) > 0 {
		printInfo("These come from upstream's code anyway: %s", strings.Join(always, ", "))
	}
	if len(releases) > 0 {
		printInfo("The catalog doesn't say how to compile these, so they're installed from releases or packages: %s", strings.Join(releases, ", "))
	}
	return items
}

// confirmAURItems asks about each AUR item and drops the declined ones.
func confirmAURItems(items []installItem, dryRun bool) ([]installItem, error) {
	if dryRun || !slices.ContainsFunc(items, func(it installItem) bool { return it.aur != nil }) {
		return items, nil
	}
	if err := checkParu(); err != nil {
		return nil, err
	}
	var kept []installItem
	for _, it := range items {
		if it.aur != nil {
			if !isInteractive() {
				return nil, fmt.Errorf("%s is only in the AUR, which always asks first, and there's no terminal here; run: paru -S --aur %s", it.tool.Name, it.tool.Name)
			}
			if !confirmAUR(*it.aur) {
				printInfo("Skipped %s", it.tool.Name)
				continue
			}
		}
		kept = append(kept, it)
	}
	return kept, nil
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
		tools := make([]registry.Tool, len(items))
		for i, it := range items {
			tools[i] = it.tool
		}
		askForSudo(tools, opts, st)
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

	// AUR builds ask questions of their own, so they run one at a time, last.
	var aurItems []installItem
	items = slices.DeleteFunc(slices.Clone(items), func(it installItem) bool {
		if it.aur != nil {
			aurItems = append(aurItems, it)
		}
		return it.aur != nil
	})

	if !opts.DryRun {
		var n int
		items, n = installPackages(items, opts, st)
		failed.Add(int32(n))
	}

	tools := make([]registry.Tool, len(items))
	for i, it := range items {
		tools[i] = it.tool
	}
	inBatches(tools, parallel, func(i int) { doOne(items[i]) })
	for _, it := range aurItems {
		doOne(it)
	}

	if n := failed.Load(); n > 0 {
		return fmt.Errorf("%d tool(s) failed to install", n)
	}
	return nil
}

// installPackages installs the pacman packages of a batch together, before
// anything that may be built against them. It returns the items that still need
// installOne, and how many failed.
func installPackages(items []installItem, opts installer.Options, st *state.State) (rest []installItem, failed int) {
	var pkgs []registry.Tool
	together := func(it installItem) bool {
		return it.tool.Installer == "system" && len(it.tool.Depends["arch"]) == 0 &&
			(it.fallback || !installer.Moving(recordedFor(it.tool, st), it.tool))
	}
	var names []string
	for _, it := range items {
		if together(it) {
			pkgs = append(pkgs, it.tool)
			names = append(names, it.tool.Name)
		}
	}
	if len(pkgs) < 2 {
		return items, 0
	}
	printInfo("Installing with pacman: %s", strings.Join(names, ", "))
	unknown, err := installer.SystemAll(pkgs, opts.AssumeYes)
	for _, name := range unknown {
		printErr("%s: pacman's repos don't have it", name)
	}
	if err != nil {
		printErr("%s: %v", strings.Join(names, ", "), err)
		failed = len(names)
	} else {
		failed = len(unknown)
	}
	for _, it := range items {
		if together(it) {
			if err != nil || slices.Contains(unknown, it.tool.Name) {
				continue
			}
			it.done = true
		}
		rest = append(rest, it)
	}
	return rest, failed
}

func installOne(it installItem, opts installer.Options, st *state.State, snap conflict.Snapshot) error {
	t := it.tool
	if !it.fallback {
		opts.Recorded = recordedFor(t, st)
	}

	// Conflict snapshot is meaningful only for berserk-managed installs:
	// "X is already installed via cargo, so don't overwrite via pipx" makes
	// no sense for a system-fallback that explicitly asked for the system
	// pkg mgr. Skip the warning for fallbacks, and for what berserk installed:
	// that one is updated, or replaced if the entry has another installer now.
	if !it.fallback && opts.Recorded.Installer == "" {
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
	if !opts.DryRun && !it.done {
		printMu.Lock()
		if it.aur != nil {
			printInfo("Installing %s (AUR)...", t.Name)
		} else if it.fallback {
			printInfo("Installing %s (pacman)...", t.Name)
		} else {
			printInfo("Installing %s (%s)...", t.Name, installer.Method(t))
		}
		printMu.Unlock()
	}

	var entry state.Entry
	if it.aur != nil {
		if opts.DryRun {
			fmt.Printf("[dry-run] would install %s from the AUR with paru, after asking\n", t.Name)
			return nil
		}
		if err := installAUR(t.Name); err != nil {
			return err
		}
	} else {
		how := installer.Install
		if it.done {
			how = installer.Inspect
		}
		var err error
		if entry, err = how(t, opts); err != nil {
			return err
		}
	}

	if opts.DryRun {
		return nil
	}

	// Before recording anything: "installed" has to mean the tool is there.
	if err := checkBins(t, opts); err != nil {
		return err
	}

	// State only tracks registry-managed installs. Fallback tools are
	// ad-hoc system pkgs the user asked for by name; recording them would
	// imply berserk owns their lifecycle, which it deliberately doesn't.
	if !it.fallback && st != nil {
		if err := settle(t, entry, st); err != nil {
			return err
		}
	}

	printMu.Lock()
	printOK("%s installed", t.Name)
	printMu.Unlock()
	return nil
}

// checkBins fails if a command the catalog promises for t is missing, and warns
// about ones the user's shell won't find.
func checkBins(t registry.Tool, opts installer.Options) error {
	notes, err := installer.CheckBins(t, opts.InstallDir)
	if len(notes) > 0 {
		printMu.Lock()
		defer printMu.Unlock()
		for _, n := range notes {
			printWarn("%s: %s", t.Name, n)
		}
	}
	return err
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
	installCmd.Flags().BoolVar(&installNoAUR, "no-aur", false, "don't look in the AUR for names that aren't in the catalog or pacman's repos")
	installCmd.Flags().StringVarP(&installProfile, "profile", "p", "", "install all tools in a profile")
	installCmd.Flags().StringSliceVarP(&installCategories, "category", "c", nil, "install all tools in one or more categories")
	installCmd.Flags().BoolVar(&installSource, "source", false, "compile upstream's newest commit instead of downloading a release, for tools whose catalog entry says how")
	installCmd.Flags().BoolVar(&installAll, "all", false, "install all tools")
	installCmd.Flags().BoolVar(&installDryRun, "dry-run", false, "show what would be installed without doing it")
	installCmd.MarkFlagsMutuallyExclusive("all", "profile", "category")
	rootCmd.AddCommand(installCmd)
}
