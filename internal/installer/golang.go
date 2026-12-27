package installer

import (
	"fmt"
	"strings"

	"github.com/thehackersbrain/berserk/internal/registry"
)

func goBuildPkg(tool registry.Tool) string {
	if tool.Package != "" {
		if !strings.Contains(tool.Package, "@") {
			return tool.Package + "@latest"
		}
		return tool.Package
	}
	pkg := fmt.Sprintf("github.com/%s", tool.Repo)
	if !strings.Contains(pkg, "@") {
		pkg += "@latest"
	}
	return pkg
}

// Go builds a tool. With a commit, that's what it builds: go looks up branches
// such as @master through its proxy, which can be behind.
func Go(tool registry.Tool, commit string) error {
	if tool.Package == "" && tool.Repo == "" {
		return fmt.Errorf("go installer: no repo or package defined for %s", tool.Name)
	}
	pkg := goBuildPkg(tool)
	if commit != "" {
		pkg, _, _ = strings.Cut(pkg, "@")
		pkg += "@" + commit
	}
	return runCmd("go", "install", pkg)
}
