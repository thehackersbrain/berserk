package installer

import "github.com/thehackersbrain/berserk/internal/registry"

func gemName(tool registry.Tool) string {
	if tool.Package != "" {
		return tool.Package
	}
	return tool.Name
}

func Gem(tool registry.Tool) error {
	return runCmd("gem", "install", "--user-install", gemName(tool))
}

func GemUpgrade(tool registry.Tool) error {
	return runCmd("gem", "update", "--user-install", gemName(tool))
}
