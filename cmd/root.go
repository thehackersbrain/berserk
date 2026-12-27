// Package cmd -- Main Handler
package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/pterm/pterm"
	"github.com/spf13/cobra"
	"github.com/thehackersbrain/berserk/internal/distro"
	"github.com/thehackersbrain/berserk/internal/installer"
	"github.com/thehackersbrain/berserk/internal/registry"
)

var rootDockerClean bool

// rootCmd's RunE is assigned in init() rather than inline so the var
// initializer doesn't reference runDockerClean — that would close an
// initialization cycle with configDir, which any code path needing the
// config-dir override path must call.
var rootCmd = &cobra.Command{
	Use:               "berserk",
	Short:             "The default package manager for Berserk Arch",
	Long:              "The default package manager for Berserk Arch: system packages, the AUR and security tools.",
	CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
}

func Execute() {
	hideUsageOnFailure(rootCmd)
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

// defaultConfigDir is the canonical install location for berserk's config dir.
// A variable so tests can replace it; it has to stay a plain string for that.
// Override with --config <dir>. The dir holds config.yaml plus one or more
// tool catalog yaml files (any *.yaml or *.yml that isn't named config.yaml).
var defaultConfigDir = "/usr/share/berserk"

// checkDistro stops every command on systems berserk doesn't support. Help
// and --version don't go through it, because cobra handles them earlier.
func checkDistro() error {
	err := distro.Check()
	if errors.Is(err, distro.ErrUnsupported) {
		return fmt.Errorf("%w\n\tv0.2.7 is the last release that ran on Kali, Parrot and Debian: https://github.com/%s/releases/tag/v0.2.7", err, berserkRepo)
	}
	return err
}

func init() {
	rootCmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if err := checkDistro(); err != nil {
			cmd.SilenceUsage = true
			return err
		}
		return nil
	}
	rootCmd.RunE = func(cmd *cobra.Command, args []string) error {
		if rootDockerClean {
			return runDockerClean(cmd)
		}
		return cmd.Help()
	}
	rootCmd.PersistentFlags().String("config", "", "config directory holding config.yaml and tool catalog yaml files (default "+defaultConfigDir+")")
	// --yes/-y maps to pacman's --noconfirm; off by default so
	// pacman can still prompt on conflicts/replacements.
	rootCmd.PersistentFlags().BoolP("yes", "y", false, "assume yes to pacman prompts (--noconfirm)")
	rootCmd.Flags().BoolVar(&rootDockerClean, "docker-clean", false, "stop all containers, remove all images, prune, delete ~/berserk volume data")
	rootCmd.SetHelpCommand(&cobra.Command{Hidden: true})
}

// configDir resolves which directory to load config and tool yaml files from.
// Explicit --config wins; otherwise we use the default install path.
func configDir() string {
	if f := rootCmd.PersistentFlags().Lookup("config"); f != nil && f.Changed {
		return filepath.Clean(f.Value.String())
	}
	return defaultConfigDir
}

// loadContext loads the catalog and the options that come from its config. The
// options are usable even with an error, for what works without a catalog.
func loadContext() (*registry.Registry, installer.Options, error) {
	// `--yes` is persistent on rootCmd, so any subcommand inherits it.
	// Lookup-then-bool keeps the rest of the codebase off cobra types.
	var assumeYes bool
	if f := rootCmd.PersistentFlags().Lookup("yes"); f != nil {
		assumeYes, _ = strconv.ParseBool(f.Value.String())
	}

	opts := installer.Options{
		InstallDir:  "/usr/local/bin",
		GithubToken: os.Getenv("GITHUB_TOKEN"),
		AssumeYes:   assumeYes,
	}

	dir := configDir()
	if err := registry.CheckVersion(dir, Version); err != nil {
		return nil, opts, err
	}
	reg, err := registry.LoadDir(dir)
	if err != nil {
		return nil, opts, fmt.Errorf("loading registry from %s: %w\n\trun %s to get the tools catalog", dir, err, pterm.Green("berserk sync"))
	}

	// GITHUB_TOKEN in the env still wins over the config because it's the way
	// most CI users set it.
	if reg.Config, err = loadConfig(dir); err != nil {
		return nil, opts, err
	}
	if opts.GithubToken == "" {
		opts.GithubToken = reg.Config.GithubToken
	}
	opts.InstallDir = expandTilde(reg.Config.InstallDir)
	installer.SetVerbose(reg.Config.Verbose)

	return reg, opts, nil
}
