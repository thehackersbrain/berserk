package cmd

import (
	"sort"
	"strings"

	"github.com/pterm/pterm"
	"github.com/spf13/cobra"
	"github.com/thehackersbrain/berserk/internal/installer"
	"github.com/thehackersbrain/berserk/internal/registry"
)

var (
	listCategories bool
	listProfiles   bool
	listContainers bool
)

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "List tools, profiles, categories, or Docker containers",
	RunE: func(cmd *cobra.Command, args []string) error {
		if listContainers {
			// The registry is only used to check container categories, so a
			// broken tool catalog must not hide the container catalog.
			containers, err := loadDockerGroups(tryLoadRegistry())
			if err != nil {
				return err
			}
			if len(containers) == 0 {
				pterm.Info.Printfln("No Docker catalog found at %s/containers — run `berserk sync` or add container yaml files.", configDir())
				return nil
			}

			data := pterm.TableData{{"NAME", "CATEGORIES", "DESCRIPTION"}}
			for _, c := range containers {
				data = append(data, []string{
					c.Name,
					truncRunes(strings.Join(c.Category, ","), 30),
					truncRunes(c.Description, 60),
				})
			}

			if err := pterm.DefaultTable.WithHasHeader().WithHeaderStyle(pterm.NewStyle(pterm.Bold)).WithData(data).Render(); err != nil {
				return err
			}

			pterm.Println()
			pterm.DefaultBasicText.Printfln("%s Docker container(s) — run one with: berserk run <name>",
				pterm.Bold.Sprintf("%d", len(containers)))
			return nil
		}

		reg, _, err := loadContext()
		if err != nil {
			return err
		}

		if listCategories {
			if len(reg.Categories) == 0 {
				pterm.Info.Println("No categories defined.")
				return nil
			}

			idx := make([]int, len(reg.Categories))
			for i := range idx {
				idx[i] = i
			}
			sort.Slice(idx, func(a, b int) bool {
				return reg.Categories[idx[a]].Name < reg.Categories[idx[b]].Name
			})

			// Containers share the category taxonomy; count them too so a
			// container-only category doesn't look empty.
			containers, err := loadDockerGroups(nil)
			if err != nil {
				pterm.Warning.Printfln("%v", err)
			}
			containerCount := map[string]int{}
			for _, c := range containers {
				for _, cat := range c.Category {
					containerCount[cat]++
				}
			}

			data := pterm.TableData{{"CATEGORY", "TOOLS", "CONTAINERS", "DESCRIPTION"}}
			for _, i := range idx {
				c := reg.Categories[i]
				data = append(data, []string{
					c.Name,
					pterm.Sprintf("%d", reg.CategoryToolCount(c.Name)),
					pterm.Sprintf("%d", containerCount[c.Name]),
					c.Description,
				})
			}

			if err := pterm.DefaultTable.WithHasHeader().WithHeaderStyle(pterm.NewStyle(pterm.Bold)).WithData(data).Render(); err != nil {
				return err
			}

			pterm.Println()
			n := len(reg.Categories)
			suffix := "ies"
			if n == 1 {
				suffix = "y"
			}
			pterm.DefaultBasicText.Printfln("%s categor%s — filter with: berserk search --category <name>, install tools with: berserk install --category <name>",
				pterm.Bold.Sprintf("%d", n), suffix)
			return nil
		}

		if listProfiles {
			if len(reg.Profiles) == 0 {
				pterm.Info.Println("No profiles defined.")
				return nil
			}

			idx := make([]int, len(reg.Profiles))
			for i := range reg.Profiles {
				idx[i] = i
			}
			sort.Slice(idx, func(a, b int) bool {
				return reg.Profiles[idx[a]].Name < reg.Profiles[idx[b]].Name
			})

			data := pterm.TableData{{"PROFILE", "TOOLS", "INCLUDES", "DESCRIPTION"}}
			for _, i := range idx {
				p := reg.Profiles[i]
				data = append(data, []string{
					p.Name,
					pterm.Sprintf("%d", reg.ProfileMemberCount(p.Name)),
					strings.Join(p.Includes, ", "),
					truncRunes(p.Description, 60),
				})
			}

			if err := pterm.DefaultTable.WithHasHeader().WithHeaderStyle(pterm.NewStyle(pterm.Bold)).WithData(data).Render(); err != nil {
				return err
			}

			pterm.Println()
			pterm.DefaultBasicText.Printfln("%s profile(s) — install one with: berserk install --profile <name>",
				pterm.Bold.Sprintf("%d", len(reg.Profiles)))
			return nil
		}

		st := loadStateOrWarn()
		present := installedSet(reg.Tools, st, false)

		installer.Describe(reg.Tools)
		if len(reg.Tools) == 0 {
			pterm.Info.Println("No tools found.")
			return nil
		}

		return renderToolTable(reg.Tools, true, present)
	},
}

func renderToolTable(tools []registry.Tool, showStatus bool, installed map[string]bool) error {
	header := []string{"NAME", "INSTALLER", "CATEGORIES", "DESCRIPTION"}
	if showStatus {
		header = append([]string{""}, header...)
	}
	data := pterm.TableData{header}

	for _, t := range tools {
		row := []string{
			t.Name,
			t.Installer,
			truncRunes(strings.Join(t.Category, ","), 30),
			truncRunes(t.Description, 60),
		}
		if showStatus {
			marker := ""
			if installed[t.Name] {
				marker = pterm.Green("✓")
			}
			row = append([]string{marker}, row...)
		}
		data = append(data, row)
	}

	return pterm.DefaultTable.WithHasHeader().WithHeaderStyle(pterm.NewStyle(pterm.Bold)).WithData(data).Render()
}

func init() {
	listCmd.Flags().BoolVarP(&listProfiles, "profiles", "p", false, "list all profiles")
	listCmd.Flags().BoolVarP(&listCategories, "categories", "c", false, "list all categories")
	listCmd.Flags().BoolVarP(&listContainers, "containers", "d", false, "list Docker containers from the catalog")
	listCmd.MarkFlagsMutuallyExclusive("profiles", "categories", "containers")
	rootCmd.AddCommand(listCmd)
}
