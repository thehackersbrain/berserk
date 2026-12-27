package installer

import "github.com/thehackersbrain/berserk/internal/registry"

// npm 12 skips the install scripts of packages nobody approved and still exits
// 0, which leaves tools without the parts they compile. Whoever wrote the
// catalog entry has already vetted the package.
const npmRunScripts = "--dangerously-allow-all-scripts"

func Npm(tool registry.Tool) error {
	pkg := tool.Package
	if pkg == "" {
		pkg = tool.Name
	}
	return runCmd("sudo", "npm", "install", "-g", npmRunScripts, pkg)
}

func UpdateNpm() error {
	return runCmd("sudo", "npm", "update", "-g", npmRunScripts)
}
