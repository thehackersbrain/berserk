package cmd

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/pterm/pterm"
	"github.com/spf13/cobra"
	"github.com/thehackersbrain/berserk/internal/installer"
	"github.com/thehackersbrain/berserk/internal/registry"
)

var infoCmd = &cobra.Command{
	Use:   "info <tool>",
	Short: "Show detailed info about a tool",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		reg, _, err := loadContext()
		if err != nil {
			return err
		}

		t, ok := reg.FindTool(args[0])
		if !ok {
			return fmt.Errorf("unknown tool: %s", args[0])
		}

		described := []registry.Tool{*t}
		installer.Describe(described)
		t = &described[0]

		pterm.DefaultHeader.WithFullWidth().WithBackgroundStyle(pterm.NewStyle(pterm.BgDefault)).
			WithTextStyle(pterm.NewStyle(pterm.Bold, pterm.FgCyan)).Println(t.Name)
		pterm.Println()

		rows := pterm.TableData{
			{"Description", t.Description},
			{"Installer", t.Installer},
			{"Categories", strings.Join(t.Category, ", ")},
		}
		fromSource := "no"
		switch {
		case t.Source != nil:
			fromSource = "with --source (" + t.Source.Installer + ")"
		case t.AlwaysCompiled():
			fromSource = "always"
		}
		rows = append(rows, []string{"From source", fromSource})
		if len(t.Steps) > 0 {
			rows = append(rows, []string{"Custom steps", fmt.Sprintf("%d step(s)", len(t.Steps))})
		}
		if len(t.Profiles) > 0 {
			rows = append(rows, []string{"Profiles", strings.Join(t.Profiles, ", ")})
		}
		if len(t.Aliases) > 0 {
			rows = append(rows, []string{"Aliases", strings.Join(t.Aliases, ", ")})
		}
		if t.Repo != "" {
			rows = append(rows, []string{"Repo", "https://github.com/" + t.Repo})
		}
		if t.Package != "" {
			rows = append(rows, []string{"Package", t.Package})
		}
		if t.AssetPattern != "" {
			rows = append(rows, []string{"Asset", t.AssetPattern})
		}
		for _, env := range []struct {
			title string
			vars  map[string]string
		}{{"Variables", t.Env}, {"In VMs", t.VMEnv}} {
			var vars []string
			for _, name := range slices.Sorted(maps.Keys(env.vars)) {
				vars = append(vars, name+"="+env.vars[name])
			}
			if len(vars) > 0 {
				rows = append(rows, []string{env.title, strings.Join(vars, "\n")})
			}
		}
		if t.PythonVersion != "" {
			rows = append(rows, []string{"Python", t.PythonVersion})
		}
		if t.ArchPackage != "" {
			rows = append(rows, []string{"Arch pkg", t.ArchPackage})
		}
		if deps := t.Depends["arch"]; len(deps) > 0 {
			rows = append(rows, []string{"Deps", strings.Join(deps, ", ")})
		}

		return pterm.DefaultTable.WithBoxed().WithLeftAlignment().WithData(rows).Render()
	},
}

func init() {
	searchCmd.AddCommand(infoCmd)
}
