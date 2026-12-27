package installer

import (
	"strings"

	"github.com/thehackersbrain/berserk/internal/registry"
)

func cargoSpec(tool registry.Tool) string {
	if tool.Package != "" {
		return tool.Package
	}
	return tool.Name
}

// cargoCrate is the crate without a version: ripgrep@14 is ripgrep.
func cargoCrate(tool registry.Tool) string {
	crate, _, _ := strings.Cut(cargoSpec(tool), "@")
	return crate
}

func Cargo(tool registry.Tool) error {
	return runCmd("cargo", "install", cargoSpec(tool))
}

// CargoReinstall forces cargo to rebuild an already-installed crate. Plain
// `cargo install` is a no-op when the crate is already present, so without
// --force `berserk update <cargo-tool>` would never actually upgrade.
func CargoReinstall(tool registry.Tool) error {
	return runCmd("cargo", "install", "--force", cargoSpec(tool))
}

func UpdateCargo() error {
	// cargo-update crate provides install-update
	return runCmd("cargo", "install-update", "-a")
}
