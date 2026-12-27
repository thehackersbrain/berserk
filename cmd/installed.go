package cmd

import (
	"os/exec"

	"github.com/thehackersbrain/berserk/internal/installer"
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
	return installer.SameWay(recordedFor(t, st), t)
}

// recordedFor is what the state has on a tool; empty if nothing.
func recordedFor(t registry.Tool, st *state.State) state.Entry {
	if st == nil {
		return state.Entry{}
	}
	e, _ := st.Entry(t.Name)
	return e
}

// asChosen turns the tools that the user chose to compile into that way of
// installing them, for updates.
func asChosen(reg *registry.Registry, st *state.State) {
	if reg == nil {
		return
	}
	for i, t := range reg.Tools {
		reg.Tools[i] = installer.Wanted(t, recordedFor(t, st))
	}
}

// settle makes the tool's links for sudo and records it.
func settle(t registry.Tool, e state.Entry, st *state.State) error {
	links, err := installer.LinkForRoot(t, e, recordedFor(t, st))
	e.Links = links
	record(t, e, st)
	return err
}

// record saves what was installed. Failing to is a warning: the tool is there.
func record(t registry.Tool, e state.Entry, st *state.State) {
	if err := st.Add(t.Name, e); err != nil {
		printMu.Lock()
		defer printMu.Unlock()
		printWarn("%s: installed, but recording state failed: %v", t.Name, err)
	}
}

// askForSudo asks for the password if any of the tools will need it.
func askForSudo(tools []registry.Tool, opts installer.Options, st *state.State) {
	for _, t := range tools {
		opts.Recorded = recordedFor(t, st)
		if installer.NeedsRoot(t, opts) {
			installer.AskForSudo()
			return
		}
	}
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
