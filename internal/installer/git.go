package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/thehackersbrain/berserk/internal/registry"
)

// GitInstallDir is the root under which repos are cloned. berserk doctor
// creates this and chowns it to the current user. A variable so tests can
// replace it; it has to stay a plain string for that.
var GitInstallDir = "/opt/berserk"

var (
	// GitVenvDir holds per-tool Python virtualenvs for entry_scripts tools.
	GitVenvDir = filepath.Join(GitInstallDir, "venvs")
	// GitBinDir holds bash shims that invoke scripts inside their venvs.
	// berserk doctor creates this and adds it to PATH.
	GitBinDir = filepath.Join(GitInstallDir, "bin")
)

func gitCloneURL(tool registry.Tool) string {
	if strings.Contains(tool.Repo, "://") || strings.HasPrefix(tool.Repo, "git@") {
		return tool.Repo
	}
	return "https://github.com/" + tool.Repo
}

func gitDest(name string) string {
	return filepath.Join(GitInstallDir, name)
}

func gitVenvPath(name string) string {
	return filepath.Join(GitVenvDir, name)
}

func gitShimPath(name string) string {
	return filepath.Join(GitBinDir, name)
}

// shimName returns the shim filename for a script: strips the file extension.
// "targetedKerberoast.py" → "targetedKerberoast"
func shimName(script string) string {
	return strings.TrimSuffix(script, filepath.Ext(script))
}

// GitClone installs a tool from a git repo. A clone that's there already is
// brought up to date instead: berserk 0.6 and older left it behind when the
// rest of the install failed.
func GitClone(tool registry.Tool) error {
	if err := EnsureGitInstallDir(); err != nil {
		return err
	}
	dest, url := gitDest(tool.Name), gitCloneURL(tool)
	if _, err := os.Lstat(dest); err == nil {
		if origin, err := output("git", "-C", dest, "remote", "get-url", "origin"); err != nil || origin != url {
			return fmt.Errorf("%s is in the way: it isn't a clone of %s", dest, url)
		}
		if err := runCmd("git", "-C", dest, "pull", "--ff-only"); err != nil {
			return err
		}
		return setupPythonRuntime(tool)
	}
	args := []string{"clone"}
	if tool.Branch != "" {
		args = append(args, "--branch", tool.Branch)
	}
	if err := runCmd("git", append(args, url, dest)...); err != nil {
		return err
	}
	if err := setupPythonRuntime(tool); err != nil {
		os.RemoveAll(gitVenvPath(tool.Name)) //nolint:errcheck
		os.RemoveAll(dest)                   //nolint:errcheck
		return err
	}
	return nil
}

func GitPull(tool registry.Tool) error {
	if _, err := os.Lstat(gitDest(tool.Name)); errors.Is(err, fs.ErrNotExist) {
		return GitClone(tool) // deleted by hand
	}
	if err := runCmd("git", "-C", gitDest(tool.Name), "pull", "--ff-only"); err != nil {
		return err
	}
	if hasPythonRuntime(tool) {
		return refreshPythonDeps(tool)
	}
	return nil
}

var gitDirMu sync.Mutex // several git tools may be installing

// EnsureGitInstallDir creates /opt/berserk for the current user, with sudo
// where that's needed.
func EnsureGitInstallDir() error {
	gitDirMu.Lock()
	defer gitDirMu.Unlock()
	if canWrite(GitInstallDir) {
		return os.MkdirAll(GitInstallDir, 0o755)
	}
	if err := runCmd("sudo", "mkdir", "-p", GitInstallDir); err != nil {
		return err
	}
	return runCmd("sudo", "chown", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), GitInstallDir)
}

func hasPythonRuntime(tool registry.Tool) bool {
	return len(tool.EntryScripts) > 0 && tool.Runtime == "python"
}

// gitRemove deletes a tool's clone, its venv and the commands made for it.
func gitRemove(name string, shims []string) error {
	dest := gitDest(name)
	if _, err := os.Lstat(dest); errors.Is(err, fs.ErrNotExist) {
		return ErrNotInstalled
	}
	for _, p := range append([]string{gitVenvPath(name), dest}, shims...) {
		err := os.RemoveAll(p)
		if errors.Is(err, fs.ErrPermission) {
			// A tool that ran with sudo leaves files of root's behind, such as
			// Python's caches.
			err = runCmd("sudo", "rm", "-rf", "--", p)
		}
		if err != nil {
			return fmt.Errorf("removing %s: %w", p, err)
		}
	}
	return nil
}

// setupPythonRuntime creates the venv, installs deps (additive: requirements.txt
// then pip_deps), and writes one bash shim per entry_scripts entry. Tools
// without entry_scripts have nothing to set up.
func setupPythonRuntime(tool registry.Tool) error {
	if !hasPythonRuntime(tool) {
		return nil
	}
	venv := gitVenvPath(tool.Name)

	if err := runCmd("python3", "-m", "venv", venv); err != nil {
		return fmt.Errorf("creating venv for %s: %w", tool.Name, err)
	}

	if err := refreshPythonDeps(tool); err != nil {
		return err
	}

	if err := os.MkdirAll(GitBinDir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", GitBinDir, err)
	}

	python := filepath.Join(venv, "bin", "python")
	dest := gitDest(tool.Name)

	for _, script := range tool.EntryScripts {
		scriptPath := filepath.Join(dest, script)
		shim := fmt.Sprintf("#!/usr/bin/env bash\nexec %s %s \"$@\"\n", python, scriptPath)
		shimPath := gitShimPath(shimName(script))
		if err := os.WriteFile(shimPath, []byte(shim), 0o755); err != nil {
			return fmt.Errorf("writing shim for %s: %w", script, err)
		}
	}
	return nil
}

// refreshPythonDeps installs/updates deps into the existing venv. Runs both
// requirements.txt (if present) and pip_deps (if any) — they are additive.
func refreshPythonDeps(tool registry.Tool) error {
	pip := filepath.Join(gitVenvPath(tool.Name), "bin", "pip")

	reqsFile := filepath.Join(gitDest(tool.Name), "requirements.txt")
	if _, err := os.Stat(reqsFile); err == nil {
		if err := runCmd(pip, "install", "-r", reqsFile); err != nil {
			return fmt.Errorf("pip install -r requirements.txt for %s: %w", tool.Name, err)
		}
	}

	if len(tool.PipDeps) > 0 {
		args := append([]string{"install"}, tool.PipDeps...)
		if err := runCmd(pip, args...); err != nil {
			return fmt.Errorf("pip install deps for %s: %w", tool.Name, err)
		}
	}

	return nil
}
