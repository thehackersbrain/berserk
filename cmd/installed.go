package cmd

import (
	"os/exec"

	"github.com/thehackersbrain/berserk/internal/registry"
	"github.com/thehackersbrain/berserk/internal/state"
)

// installedSet decides whether each tool counts as installed. The state
// file is the source of truth — we only record entries on confirmed
// install success, so it doesn't suffer from the impacket-style problem
// where the catalog name doesn't match any binary on PATH.
//
// pathFallback toggles a secondary "is this name on PATH?" check. The
// `list` command keeps it off so the green ✓ marker only flags tools
// berserk actually installed; `search --installed` turns it on so users
// can grep for tools that exist on the box regardless of provenance.
//
// st may be nil; in that case only the PATH heuristic applies.
func installedSet(tools []registry.Tool, st *state.State, pathFallback bool) map[string]bool {
	out := make(map[string]bool, len(tools))
	for _, t := range tools {
		if st != nil && st.Has(t.Name) {
			out[t.Name] = true
			continue
		}
		if pathFallback {
			if _, err := exec.LookPath(t.Name); err == nil {
				out[t.Name] = true
			}
		}
	}
	return out
}

// installedByBerserk reports whether the state has this tool, installed the way
// its catalog entry says now.
func installedByBerserk(t registry.Tool, st *state.State) bool {
	if st == nil {
		return false
	}
	e, ok := st.Entry(t.Name)
	return ok && e.Installer == t.Installer
}

// loadStateOrWarn loads state and surfaces a non-fatal warning on failure.
// Read paths shouldn't abort just because the state file is unreadable —
// PATH fallback still gives a usable (if less accurate) answer.
func loadStateOrWarn() *state.State {
	st, err := state.Load()
	if err != nil {
		printWarn("could not load install state: %v (falling back to PATH lookup)", err)
		return nil
	}
	return st
}
