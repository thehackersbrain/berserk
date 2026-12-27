package cmd

import (
	"strings"
	"testing"
)

// The usage text helps with a wrong flag or argument. After anything else it
// only buries the error.
func TestUsageOnlyForWrongFlagsAndArguments(t *testing.T) {
	const tools = "tools:\n  - {name: scan, installer: cargo}\n  - {name: ai, installer: npm}\n"

	for _, line := range []string{
		"install --nope", "install", "install --all scan", "install --all --profile x", "install --profile x scan",
		"install --category web scan", "install --category=", "search info", "search info a b", "remove", "run", "search", "search a b",
		"update --backend nope", "update --backend npm scan", "update --profile x scan", "update --tools scan", "testing enable x",
	} {
		t.Run("wrong/"+line, func(t *testing.T) {
			s := newFakeOS(t)
			r := s.run(catalog(t, map[string]*string{"t.yaml": ptr(tools)}), strings.Fields(line)...)
			wantCode(t, r, 1)
			mustContain(t, r, "Error: ", "Usage:\n  berserk "+strings.Fields(line)[0])
			s.wantChanges()
		})
	}

	broken := map[string]*string{"t.yaml": ptr("tools: [")}
	for _, tc := range []struct {
		line    string
		catalog map[string]*string
		fail    string
	}{
		{line: "install scan", fail: "cargo install scan"},
		{line: "update scan", fail: "cargo install --force*"},
		{line: "update", fail: "sudo pacman*"},
		{line: "update --backend pipx", fail: "pipx upgrade-all"},
		{line: "remove ai"},
		{line: "install --no-aur nosuchtool"},
		{line: "install --profile nosuch"},
		{line: "install --category nosuch"},
		{line: "update nosuchtool"},
		{line: "search info nosuchtool"},
		{line: "run nosuchtool"},
		{line: "install scan", catalog: broken},
		{line: "list", catalog: broken},
	} {
		name := "failed/" + tc.line
		files := tc.catalog
		if files == nil {
			files = map[string]*string{"t.yaml": ptr(tools)}
		} else {
			name += " with a broken catalog"
		}
		t.Run(name, func(t *testing.T) {
			s := newFakeOS(t)
			if tc.fail != "" {
				s.set("fail", tc.fail)
			}
			r := s.run(catalog(t, files), strings.Fields(tc.line)...)
			wantCode(t, r, 1)
			mustContain(t, r, "Error: ")
			mustNotContain(t, r, "Usage:", "Flags:")
		})
	}
}
