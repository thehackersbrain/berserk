package installer

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/thehackersbrain/berserk/internal/registry"
	"github.com/thehackersbrain/berserk/internal/state"
)

// ProgramDir has the programs that need variables, one folder per tool. Their
// commands are scripts that set those and start the program. A variable so tests
// can replace it.
var ProgramDir = "/usr/local/lib/berserk"

func hasEnv(tool registry.Tool) bool {
	return tool.Installer == "binary" && len(tool.Env)+len(tool.VMEnv) > 0
}

func programPath(tool registry.Tool, bin string) string {
	return filepath.Join(ProgramDir, tool.Name, filepath.Base(bin))
}

const scriptMark = "#!/bin/sh\n# Written by berserk: "

// isStartScript looks at the file, because the state may not say: berserk 0.8
// leaves out what it doesn't know when it writes the state.
func isStartScript(file string) bool {
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close() //nolint:errcheck
	head := make([]byte, len(scriptMark))
	_, err = io.ReadFull(f, head)
	return err == nil && string(head) == scriptMark
}

// startScript sets the entry's variables, except those the user has set, and
// starts the program. The VM is detected at every start, because a disk can move
// between machines. Its variables go first, so they win over the others.
func startScript(tool registry.Tool, bin string) string {
	var b strings.Builder
	fmt.Fprintf(&b, scriptMark+"env and vm_env in the catalog entry of %s.\n# Variables that are set already stay as they are.\n", tool.Name)
	set := func(env map[string]string, indent string) {
		for _, name := range slices.Sorted(maps.Keys(env)) {
			fmt.Fprintf(&b, "%s[ -n \"${%s+set}\" ] || export %s=%s\n", indent, name, name, shellQuote(env[name]))
		}
	}
	if len(tool.VMEnv) > 0 {
		b.WriteString("if systemd-detect-virt -q --vm 2>/dev/null; then\n")
		set(tool.VMEnv, "  ")
		b.WriteString("fi\n")
	}
	set(tool.Env, "")
	fmt.Fprintf(&b, "exec %s \"$@\"\n", shellQuote(programPath(tool, bin)))
	return b.String()
}

// EnvChanged reports whether a recorded tool's variables aren't those of its
// catalog entry any more. A tool with a missing file is left to a new install.
func EnvChanged(tool registry.Tool, e state.Entry) bool {
	if tool.Installer != "binary" || !SameWay(e, tool) || len(e.Bins) == 0 {
		return false
	}
	for _, f := range slices.Concat(e.Bins, e.Programs) {
		if !exists(f) {
			return false
		}
	}
	if !hasEnv(tool) {
		return len(e.Programs) > 0
	}
	return slices.ContainsFunc(e.Bins, func(bin string) bool {
		now, err := os.ReadFile(bin)
		return !slices.Contains(e.Programs, programPath(tool, bin)) || err != nil || string(now) != startScript(tool, bin)
	})
}

// ApplyEnv brings a recorded tool's variables in line with its catalog entry,
// without a download, and returns what to record.
func ApplyEnv(tool registry.Tool, e state.Entry) (state.Entry, error) {
	tmp, err := os.MkdirTemp("", "berserk-env-*")
	if err != nil {
		return e, err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck

	old := e.Programs
	e.Programs = nil
	for _, bin := range e.Bins {
		program := programPath(tool, bin)
		installed := isStartScript(bin)
		if installed && !exists(program) {
			return e, fmt.Errorf("%s is missing; install it again", program)
		}
		if !hasEnv(tool) {
			if installed {
				if err := putProgram(program, bin); err != nil {
					return e, err
				}
			}
			continue
		}
		if !installed {
			if err := putProgram(bin, program); err != nil {
				return e, err
			}
		}
		e.Programs = append(e.Programs, program)
		script := filepath.Join(tmp, filepath.Base(bin))
		if err := os.WriteFile(script, []byte(startScript(tool, bin)), 0o755); err != nil {
			return e, err
		}
		if err := putProgram(script, bin); err != nil {
			return e, err
		}
	}
	return e, removePrograms(old, e.Programs)
}

// putProgram copies a program to where it's installed, with sudo where that's
// root's. It replaces the file, so the old one may be running.
func putProgram(from, to string) error {
	if canWrite(filepath.Dir(to)) {
		return runCmd("install", "-D", "-m", "0755", from, to)
	}
	return runCmd("sudo", "install", "-D", "-m", "0755", from, to)
}

// removePrograms deletes the old programs that aren't among the new ones, and
// their folder once it's empty.
func removePrograms(old, now []string) error {
	old = slices.DeleteFunc(slices.Clone(old), func(f string) bool { return slices.Contains(now, f) })
	if len(old) == 0 {
		return nil
	}
	if err := removeFiles(old); err != nil && !errors.Is(err, ErrNotInstalled) {
		return err
	}
	dir := filepath.Dir(old[0])
	if left, err := os.ReadDir(dir); err != nil || len(left) > 0 {
		return nil
	}
	if err := os.Remove(dir); errors.Is(err, os.ErrPermission) {
		return runCmd("sudo", "rmdir", "--", dir)
	}
	return nil
}
