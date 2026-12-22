package installer

import "github.com/thehackersbrain/berserk/internal/registry"

// systemPkg is the pacman package for a `system` tool: arch_package, or the
// tool's own name when that's unset.
func systemPkg(tool registry.Tool) string {
	if tool.ArchPackage != "" {
		return tool.ArchPackage
	}
	return tool.Name
}

func System(tool registry.Tool, assumeYes bool) error {
	return runPacman(assumeYes, []string{"-S", "--needed"}, systemPkg(tool))
}

// SystemUpdate makes `berserk update <system-tool>` actually pull a newer
// version. It's a full `pacman -Syu`: refreshing the db for one package alone
// would be a partial upgrade, which Arch doesn't support.
func SystemUpdate(tool registry.Tool, assumeYes bool) error {
	return runPacman(assumeYes, []string{"-Syu"}, systemPkg(tool))
}

// SystemRemove uninstalls a `system` tool. -Rns also removes dependencies
// nothing else needs (-s) and skips saving backup copies of the package's
// config files (-n).
func SystemRemove(tool registry.Tool, assumeYes bool) error {
	return runPacman(assumeYes, []string{"-Rns"}, systemPkg(tool))
}

func runPacman(assumeYes bool, op []string, pkgs ...string) error {
	args := append([]string{"pacman"}, op...)
	if assumeYes {
		args = append(args, "--noconfirm")
	}
	return runPkgMgrCmd(assumeYes, append(args, pkgs...)...)
}
