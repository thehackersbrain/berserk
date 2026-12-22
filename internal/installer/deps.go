package installer

import (
	"fmt"
	"os"

	"github.com/thehackersbrain/berserk/internal/registry"
)

// installDeps installs every system package listed in tool.Depends["arch"]
// before the main installer runs. Batched into a single pacman invocation —
// N subprocess calls would re-resolve the package universe N times. Returns
// nil with no work when no deps are declared. assumeYes adds `--noconfirm`;
// off by default because non-interactive mode hides legitimate conflict
// prompts.
func installDeps(tool registry.Tool, dryRun, assumeYes bool) error {
	deps := tool.Depends["arch"]
	if len(deps) == 0 {
		return nil
	}

	if dryRun {
		fmt.Fprintf(os.Stderr, "[dry-run] would install deps for %s: %v\n", tool.Name, deps)
		return nil
	}

	fmt.Fprintf(os.Stderr, "  Installing deps for %s: %v\n", tool.Name, deps)
	return runPacman(assumeYes, []string{"-S", "--needed"}, deps...)
}
