package installer

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/thehackersbrain/berserk/internal/registry"
	"github.com/thehackersbrain/berserk/internal/state"
)

type Options struct {
	InstallDir  string
	GithubToken string
	DryRun      bool
	// AssumeYes routes `--yes` through to pacman as `--noconfirm`. Off by default —
	// non-interactive mode masks legitimate prompts (replace-on-conflict,
	// downgrade confirmations) that the user often needs to see.
	AssumeYes bool
	// Recorded is what berserk's state has on this tool; empty if nothing.
	Recorded state.Entry
}

// installed says that berserk already installed this tool, with this installer.
func (o Options) installed(tool registry.Tool) bool { return o.Recorded.Installer == tool.Installer }

// SetVerbose toggles the package-level Verbose flag that runCmd reads.
// Call once at startup before any Install/Update/Remove invocation —
// it's not threaded through Options because verbosity isn't a per-tool
// decision.
func SetVerbose(v bool) { Verbose = v }

// Install installs a tool, and returns what to record about it.
func Install(tool registry.Tool, opts Options) (state.Entry, error) {
	if opts.DryRun {
		if err := installDeps(tool, true, opts.AssumeYes); err != nil {
			return state.Entry{}, err
		}
		if Moving(opts.Recorded, tool) {
			fmt.Printf("[dry-run] would move %s from %s to %s\n", tool.Name, RecordedMethod(opts.Recorded), Method(tool))
			return state.Entry{}, nil
		}
		fmt.Printf("[dry-run] would install %s via %s\n", tool.Name, Method(tool))
		return state.Entry{}, nil
	}

	if err := installDeps(tool, false, opts.AssumeYes); err != nil {
		return state.Entry{}, fmt.Errorf("installing deps for %s: %w", tool.Name, err)
	}
	how := install
	if Moving(opts.Recorded, tool) {
		how = replace
		if opts.installed(tool) && tool.Installer != "go" && tool.Installer != "custom" {
			// The same package from another place. These installers know it by
			// its name, so there's no old copy that could be removed.
			how = update
		}
	}
	from, err := how(tool, opts)
	if err != nil {
		return state.Entry{}, err
	}
	return finished(tool, opts, from)
}

// install runs a tool's installer. It returns the version only for binary and
// custom tools, where it can't be looked up afterwards.
func install(tool registry.Tool, opts Options) (from Upstream, err error) {
	switch tool.Installer {
	case "pipx":
		return from, Pipx(tool, opts.installed(tool))
	case "cargo":
		return buildLatest(tool, func(commit string) error { return Cargo(tool, commit) })
	case "go":
		return buildLatest(tool, func(commit string) error { return Go(tool, commit) })
	case "gem":
		return from, Gem(tool)
	case "npm":
		return from, Npm(tool, opts.installed(tool))
	case "binary":
		from.Version, err = Binary(tool, opts.InstallDir, opts.GithubToken)
		return from, err
	case "git":
		return from, GitClone(tool)
	case "system":
		return from, System(tool, opts.AssumeYes)
	case "custom":
		// First, so a release that comes out meanwhile isn't missed next time.
		if HasUpstream(tool) {
			if from, err = Latest(tool); err != nil {
				fmt.Fprintf(os.Stderr, "  %s: couldn't find out which version this is: %v\n", tool.Name, err)
			}
		}
		return from, CustomInstall(tool)
	default:
		return from, fmt.Errorf("unknown installer: %s", tool.Installer)
	}
}

// buildLatest compiles a tool. For one that follows a repo's commits, that's the
// newest commit; for others build gets "".
func buildLatest(tool registry.Tool, build func(commit string) error) (from Upstream, err error) {
	if HasUpstream(tool) {
		if from, err = Latest(tool); err != nil {
			return from, err
		}
	}
	return from, build(from.Commit)
}

// Update upgrades an already-installed tool. Some installers' Install paths
// are idempotent on upgrade (go install replaces, binary refetches latest);
// pipx, cargo, gem, and system need explicit upgrade commands — `pipx install`
// errors on "already installed", `cargo install` skips already-installed
// crates without --force, `gem install` won't bump versions, and `pacman -S
// --needed` skips packages already present.
//
// A tool whose catalog entry changed its installer is installed the new way.
func Update(tool registry.Tool, opts Options) (state.Entry, error) {
	if Moving(opts.Recorded, tool) {
		return Install(tool, opts)
	}
	if opts.DryRun {
		if err := installDeps(tool, true, opts.AssumeYes); err != nil {
			return state.Entry{}, err
		}
		fmt.Printf("[dry-run] would update %s via %s\n", tool.Name, Method(tool))
		return state.Entry{}, nil
	}
	// Re-run deps before update so a tool that grew a new dependency in the
	// catalog gets it on next `berserk update <tool>`. pacman --needed
	// is idempotent on already-present packages.
	if err := installDeps(tool, false, opts.AssumeYes); err != nil {
		return state.Entry{}, fmt.Errorf("installing deps for %s: %w", tool.Name, err)
	}
	if tool.Compiled && !opts.Recorded.Updated.IsZero() {
		// Compiling takes long, so only for a new commit.
		latest, err := Latest(tool)
		if err != nil {
			return state.Entry{}, err
		}
		if latest.Commit == opts.Recorded.Commit && !slices.ContainsFunc(opts.Recorded.Bins, func(b string) bool { return !exists(b) }) {
			fmt.Fprintf(os.Stderr, "  %s already is upstream's newest commit, %s\n", tool.Name, latest)
			return opts.Recorded, nil
		}
	}
	from, err := update(tool, opts)
	if err != nil {
		return state.Entry{}, err
	}
	return finished(tool, opts, from)
}

// finished looks up what to record, and deletes what an earlier version of the
// catalog entry installed and this one doesn't. The other installers do that
// themselves.
func finished(tool registry.Tool, opts Options, from Upstream) (state.Entry, error) {
	e := inspected(tool, opts, from)
	if tool.Installer != "binary" || len(e.Bins) == 0 {
		return e, nil
	}
	if hasEnv(tool) {
		for _, b := range e.Bins {
			if p := programPath(tool, b); exists(p) {
				e.Programs = append(e.Programs, p)
			}
		}
	}
	// Last, because the old copy's remove_steps may delete the same files.
	var menuErr error
	if len(e.Bins) == 1 && isAppImage(appImageOf(e)) {
		if e.Files, menuErr = AddMenu(e); menuErr != nil {
			fmt.Fprintf(os.Stderr, "  %s: installed, but without its menu entry: %v\n", tool.Name, menuErr)
		}
	}
	if !opts.installed(tool) {
		return e, nil
	}
	if err := removePrograms(opts.Recorded.Programs, e.Programs); err != nil {
		return e, fmt.Errorf("updated, but its old program is still there: %w", err)
	}
	if menuErr != nil {
		e.Files = opts.Recorded.Files // they still start it
	}
	old := slices.DeleteFunc(slices.Clone(opts.Recorded.Files), func(f string) bool { return slices.Contains(e.Files, f) })
	if err := removeMenu(old); err != nil {
		return e, fmt.Errorf("updated, but its old menu entry is still there: %w", err)
	}
	for _, old := range opts.Recorded.Bins {
		if slices.ContainsFunc(e.Bins, func(b string) bool { return b == old || sameFile(b, old) }) {
			continue
		}
		if err := removeFiles([]string{old}); err != nil && !errors.Is(err, ErrNotInstalled) {
			return e, fmt.Errorf("updated, but its old command is still there: %w", err)
		}
	}
	return e, nil
}

func update(tool registry.Tool, opts Options) (from Upstream, err error) {
	switch tool.Installer {
	case "pipx":
		return from, PipxReinstall(tool)
	case "cargo":
		return buildLatest(tool, func(commit string) error { return CargoReinstall(tool, commit) })
	case "gem":
		return from, GemUpgrade(tool)
	case "git":
		return from, GitPull(tool)
	case "system":
		return from, nil // by the caller, with one SystemUpgrade for all of them
	default:
		// The rest get the latest by installing again.
		return install(tool, opts)
	}
}
