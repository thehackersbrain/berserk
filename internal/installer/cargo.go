package installer

import (
	"errors"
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

// UpdateCargo updates everything cargo installed. That takes cargo-update;
// without it, only the given tools: `cargo install` builds a crate again when
// there's a newer version.
func UpdateCargo(tools []registry.Tool) error {
	if HasCargoUpdate() {
		return runCmd("cargo", "install-update", "-a")
	}
	var errs []error
	for _, t := range tools {
		errs = append(errs, Cargo(t))
	}
	return errors.Join(errs...)
}

// HasCargoUpdate looks for cargo-update's command, also where only cargo itself
// would find it.
func HasCargoUpdate() bool {
	dirs := pathDirs()
	if own, err := binDirs(registry.Tool{Installer: "cargo"}, "", nil); err == nil {
		dirs = append(dirs, own...)
	}
	return len(findBins("cargo-install-update", dirs)) > 0
}
