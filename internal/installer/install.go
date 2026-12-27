package installer

import (
	"fmt"
	"os"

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
	// Installed says that berserk's state already has this tool, installed
	// with the same installer.
	Installed bool
}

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
		fmt.Printf("[dry-run] would install %s via %s\n", tool.Name, tool.Installer)
		return state.Entry{}, nil
	}

	if err := installDeps(tool, false, opts.AssumeYes); err != nil {
		return state.Entry{}, fmt.Errorf("installing deps for %s: %w", tool.Name, err)
	}
	from, err := install(tool, opts)
	if err != nil {
		return state.Entry{}, err
	}
	return inspected(tool, opts, from), nil
}

// install runs a tool's installer. It returns the version only for binary and
// custom tools, where it can't be looked up afterwards.
func install(tool registry.Tool, opts Options) (from Upstream, err error) {
	switch tool.Installer {
	case "pipx":
		return from, Pipx(tool, opts.Installed)
	case "cargo":
		return from, Cargo(tool)
	case "go":
		return from, Go(tool)
	case "gem":
		return from, Gem(tool)
	case "npm":
		return from, Npm(tool, opts.Installed)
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

// Update upgrades an already-installed tool. Some installers' Install paths
// are idempotent on upgrade (go install replaces, binary refetches latest);
// pipx, cargo, gem, and system need explicit upgrade commands — `pipx install`
// errors on "already installed", `cargo install` skips already-installed
// crates without --force, `gem install` won't bump versions, and `pacman -S
// --needed` skips packages already present.
func Update(tool registry.Tool, opts Options) (state.Entry, error) {
	if opts.DryRun {
		if err := installDeps(tool, true, opts.AssumeYes); err != nil {
			return state.Entry{}, err
		}
		fmt.Printf("[dry-run] would update %s via %s\n", tool.Name, tool.Installer)
		return state.Entry{}, nil
	}
	// Re-run deps before update so a tool that grew a new dependency in the
	// catalog gets it on next `berserk update <tool>`. pacman --needed
	// is idempotent on already-present packages.
	if err := installDeps(tool, false, opts.AssumeYes); err != nil {
		return state.Entry{}, fmt.Errorf("installing deps for %s: %w", tool.Name, err)
	}
	from, err := update(tool, opts)
	if err != nil {
		return state.Entry{}, err
	}
	return inspected(tool, opts, from), nil
}

func update(tool registry.Tool, opts Options) (from Upstream, err error) {
	switch tool.Installer {
	case "pipx":
		return from, PipxReinstall(tool)
	case "cargo":
		return from, CargoReinstall(tool)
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
