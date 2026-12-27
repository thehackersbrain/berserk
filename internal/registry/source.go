package registry

import (
	"fmt"
	"strings"
)

// FromSource is the tool the way its `source` block installs it: compiled from
// upstream's newest commit. Tools without the block stay as they are.
func (t Tool) FromSource() Tool {
	if t.Source == nil {
		return t
	}
	s := *t.Source
	s.Name, s.Description = t.Name, t.Description
	s.Category, s.Profiles, s.Aliases = t.Category, t.Profiles, t.Aliases
	s.Root = t.Root
	if len(s.Bins) == 0 {
		s.Bins = t.Bins
	}
	if len(s.RemoveSteps) == 0 {
		s.RemoveSteps = t.RemoveSteps
	}
	s.Compiled, s.Entry = true, &t
	return s
}

// AlwaysCompiled reports whether installing the tool builds it from upstream's
// code anyway, or runs that code directly.
func (t Tool) AlwaysCompiled() bool {
	switch t.Installer {
	case "go", "cargo", "git":
		return true
	case "pipx":
		return t.Repo != ""
	case "custom":
		return t.Branch != ""
	}
	return false
}

// GoRepo is the git repo of a go tool's package, or "" when its path doesn't
// tell: github.com/o/tool/v2/cmd/x is in github.com/o/tool.
func (t Tool) GoRepo() string {
	if t.Repo != "" {
		return "https://github.com/" + firstParts(t.Repo, 2)
	}
	for _, host := range []string{"github.com", "gitlab.com", "codeberg.org", "bitbucket.org"} {
		if path, ok := strings.CutPrefix(t.Package, host+"/"); ok {
			return "https://" + host + "/" + firstParts(path, 2)
		}
	}
	return ""
}

func firstParts(path string, n int) string {
	path, _, _ = strings.Cut(path, "@")
	parts := strings.Split(path, "/")
	return strings.Join(parts[:min(n, len(parts))], "/")
}

func (t Tool) sourceProblems(ctx string) []string {
	if t.Source == nil {
		return nil
	}
	ctx += ": source"
	s := t.Source
	if s.Source != nil {
		return []string{ctx + ": can't have a 'source' of its own"}
	}
	switch s.Installer {
	case "binary", "system", "npm", "gem":
		return []string{fmt.Sprintf("%s: '%s' doesn't compile the tool (use go, cargo, git, pipx or custom)", ctx, s.Installer)}
	}
	if errs := s.installerProblems(ctx); len(errs) > 0 {
		return errs
	}
	if s.Repo == "" && (s.Installer != "go" || s.GoRepo() == "") {
		return []string{ctx + ": needs a 'repo', to see when there's a new commit"}
	}
	return nil
}
