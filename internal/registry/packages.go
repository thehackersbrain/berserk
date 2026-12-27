package registry

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// A name ends up on pacman's command line, so nothing that could pass for a
// flag gets through.
var packageName = regexp.MustCompile(`^[A-Za-z0-9@_+][A-Za-z0-9@._+-]*$`)

// addPackages makes a `system` tool of every pacman package that a profile or
// category lists, so that the rest of berserk needn't know about the lists.
func (r *Registry) addPackages() error {
	type listed struct {
		tool Tool
		by   []string
	}
	var names []string
	byName := map[string]*listed{}
	add := func(pkg, by string) (*Tool, error) {
		if !packageName.MatchString(pkg) {
			return nil, fmt.Errorf("%s: %q isn't a pacman package name", by, pkg)
		}
		l := byName[pkg]
		if l == nil {
			l = &listed{tool: Tool{Name: pkg, Installer: "system"}}
			byName[pkg] = l
			names = append(names, pkg)
		}
		if !slices.Contains(l.by, by) {
			l.by = append(l.by, by)
		}
		return &l.tool, nil
	}
	for _, p := range r.Profiles {
		for _, pkg := range p.Packages {
			t, err := add(pkg, "profile "+p.Name)
			if err != nil {
				return err
			}
			if !slices.Contains(t.Profiles, p.Name) {
				t.Profiles = append(t.Profiles, p.Name)
			}
		}
	}
	for _, c := range r.Categories {
		for _, pkg := range c.Packages {
			t, err := add(pkg, "category "+c.Name)
			if err != nil {
				return err
			}
			if !slices.Contains(t.Category, c.Name) {
				t.Category = append(t.Category, c.Name)
			}
		}
	}

	var errs []string
	for _, t := range r.Tools {
		own := append([]string{t.Name}, t.Aliases...)
		if t.Installer == "system" && t.ArchPackage != "" {
			own = append(own, t.ArchPackage)
		}
		for _, name := range own {
			if l := byName[name]; l != nil {
				errs = append(errs, fmt.Sprintf("package %q of %s also has a tool entry (%s); set the profiles and categories there", name, strings.Join(l.by, ", "), t.Name))
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("tool registry validation:\n  - %s", strings.Join(errs, "\n  - "))
	}
	for _, name := range names {
		r.Tools = append(r.Tools, byName[name].tool)
	}
	return nil
}
