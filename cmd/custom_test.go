package cmd

// Custom steps run in a real shell, with the fakes on PATH.

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// customCatalog has one custom tool, "own", with these steps.
func customCatalog(t *testing.T, steps ...string) string {
	t.Helper()
	body, err := yaml.Marshal(map[string]any{"tools": []any{
		map[string]any{"name": "own", "installer": "custom", "steps": steps},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return catalog(t, map[string]*string{"packages/tools.yaml": ptr(string(body))})
}

type customCase struct {
	steps []string
	want  map[string]string // files in the home directory afterwards
}

func TestCustomSteps(t *testing.T) {
	for name, tc := range map[string]customCase{
		"in order": {
			steps: []string{"echo one > log", "echo two >> log", "echo three >> log"},
			want:  map[string]string{"log": "one\ntwo\nthree\n"},
		},
		"HOME and ~": {
			steps: []string{"mkdir -p $HOME/a", "echo x > ~/a/b", `echo "$HOME" | wc -l > "${HOME}/a/c"`},
			want:  map[string]string{"a/b": "x\n", "a/c": "1\n"},
		},
		"cd inside one step": {
			steps: []string{"mkdir -p src && cd src && echo built > out"},
			want:  map[string]string{"src/out": "built\n"},
		},
		"multi-line step with a heredoc": {
			steps: []string{"mkdir -p bin\ncat > bin/own <<'END'\n#!/bin/sh\necho \"it's own\"\nEND\nchmod +x bin/own\n", "bin/own > out"},
			want:  map[string]string{"out": "it's own\n"},
		},
		"pipes and quotes": {
			steps: []string{`printf 'b\na\n' | sort | tr '\n' ' ' > out`},
			want:  map[string]string{"out": "a b "},
		},
		"commands with sudo": {
			steps: []string{"sudo npm install -g helper && helper > out"},
			want:  map[string]string{"out": "helper 1.0.0 from npm\n"},
		},
		"variables": {
			steps: []string{`dir=src; mkdir "$dir"; echo "in ${dir}" > "$dir/out"`},
			want:  map[string]string{"src/out": "in src\n"},
		},
		"command output in a variable": {
			steps: []string{`v=$(echo 1.2); echo "v$v" > out`},
			want:  map[string]string{"out": "v1.2\n"},
		},
		"awk fields": {
			steps: []string{`echo one two | awk '{print $2}' > out`},
			want:  map[string]string{"out": "two\n"},
		},
		"$? and $$": {
			steps: []string{`false || echo "$?" > out; test -n "$$"`},
			want:  map[string]string{"out": "1\n"},
		},
		"single quotes keep a dollar": {
			steps: []string{`echo 'costs $HOME' > out`},
			want:  map[string]string{"out": "costs $HOME\n"},
		},
		"heredocs with and without variables": {
			steps: []string{"n=5\ncat > a <<END\nn is $n\nEND\ncat > b <<'END'\nn is $n\nEND\n"},
			want:  map[string]string{"a": "n is 5\n", "b": "n is $n\n"},
		},
		"variables carry over to later steps": {
			steps: []string{"dir=src", `mkdir "$dir"`, `echo "$dir" > "$dir/out"`},
			want:  map[string]string{"src/out": "src\n"},
		},
		"so do cd and functions": {
			steps: []string{"mkdir src && cd src", `say() { echo "said $1"; }`, "say hi > out"},
			want:  map[string]string{"src/out": "said hi\n"},
		},
		"it's bash": {
			steps: []string{"a=(one two)", `[[ ${a[1]} == t* ]] && cat <(echo "${a[1]}") > out`},
			want:  map[string]string{"out": "two\n"},
		},
		"a trap runs after the last step": { // as en-croissant's does
			steps: []string{"set -eu\ncd \"$(mktemp -d)\"\ntrap 'echo cleaned >> ~/out; rm -rf \"$(pwd)\"' EXIT", "pwd > ~/dir; echo built > ~/out"},
			want:  map[string]string{"out": "built\ncleaned\n"},
		},
		"exit 0 at the very end": {
			steps: []string{"echo one > out", "if test -e out; then exit 0; fi; false"},
			want:  map[string]string{"out": "one\n"},
		},
		"failures a step handles itself": {
			steps: []string{"false || true\nif ! false; then echo a > out; fi\ngrep -q x /dev/null || echo b >> out\n! false"},
			want:  map[string]string{"out": "a\nb\n"},
		},
		"a step can turn it off": {
			steps: []string{"set +e\nfalse\necho x > out"},
			want:  map[string]string{"out": "x\n"},
		},
		"a comment as a step": {
			steps: []string{"# get ready", "echo x > out # done"},
			want:  map[string]string{"out": "x\n"},
		},
	} {
		t.Run(name, func(t *testing.T) { tc.check(t) })
	}
}

func (tc customCase) check(t *testing.T) {
	t.Helper()
	s := newFakeOS(t)
	r := s.run(customCatalog(t, tc.steps...), "install", "own")
	wantCode(t, r, 0)
	mustContain(t, r, "own installed")
	if !s.recorded("own") {
		t.Error("not recorded")
	}
	for file, want := range tc.want {
		if got := s.read("home/" + file); got != want {
			t.Errorf("%s has %q, want %q\n%s", file, got, want, r.out())
		}
	}
}

func TestCustomStepsFromAScript(t *testing.T) {
	url := github.url + "/install.sh"
	for name, step := range map[string]string{
		"curl | bash":  "curl -fsSL " + url + " | bash",
		"bash <(curl)": "bash -c 'bash <(curl -fsSL " + url + ")'",
	} {
		t.Run(name, func(t *testing.T) {
			s := newFakeOS(t)
			github.page("/install.sh", "#!/bin/bash\nx=script\necho \"from the $x\" > ~/out\n")
			r := s.run(customCatalog(t, step), "install", "own")
			wantCode(t, r, 0)
			mustContain(t, r, "may prompt for your sudo password")
			if got := s.read("home/out"); got != "from the script\n" {
				t.Errorf("out has %q\n%s", got, r.out())
			}
		})
	}
}

func TestCustomStepFailureStopsTheInstall(t *testing.T) {
	for name, step := range map[string]string{
		"last command fails":       "echo x; false",
		"exit code":                "exit 3",
		"unknown command":          "nosuchcommand --now",
		"syntax error":             "if true; then",
		"failed download":          "curl -fsSL " + github.url + "/gone.sh -o install.sh",
		"no network":               "curl -fsSL https://example.org/install.sh -o install.sh",
		"&& chain":                 "false && echo never",
		"early exit 0":             "exit 0",
		"unclosed quote":           "echo 'oops",
		"dead URL into bash":       "curl -fsSL " + github.url + "/gone.sh | bash",
		"dead URL into sudo bash":  "curl -fsSL " + github.url + "/gone.sh | sudo bash",
		"no network into bash":     "curl -fsSL https://example.org/install.sh | bash",
		"broken script into bash":  "echo 'echo hi; exit 4' | bash",
		"first line of several":    "false\necho more",
		"middle of a pipe":         "echo x | false | cat",
		"download into a variable": "s=$(curl -fsSL " + github.url + "/gone.sh)\necho \"$s\"",
		"cd to a missing folder":   "cd nosuchdir; echo more",
	} {
		t.Run(name, func(t *testing.T) {
			s := newFakeOS(t)
			r := s.run(customCatalog(t, "echo before > first", step, "echo after > last"), "install", "own")
			wantCode(t, r, 1)
			mustContain(t, r, "own: step 2 of 3 ", "1 tool(s) failed to install")
			mustNotContain(t, r, "own installed", "[custom step 3/3]")
			if !s.exists("home/first") || s.exists("home/last") {
				t.Errorf("it should run up to the failing step and no further\n%s", r.out())
			}
			if s.recorded("own") {
				t.Errorf("a failed install was recorded:\n%s", s.state())
			}
		})
	}
}

func TestCustomStepsAreShown(t *testing.T) {
	s := newFakeOS(t)
	r := s.run(customCatalog(t, `echo "it's one" >&2`, "echo two >&2"), "install", "own")
	wantCode(t, r, 0)
	// Each header comes right before what its step prints.
	mustContain(t, r, "\n[custom step 1/2] echo \"it's one\" >&2\nit's one\n\n[custom step 2/2] echo two >&2\ntwo\n")
	if strings.Contains(r.out(), "may prompt for your sudo password") {
		t.Error("announced sudo for steps that don't use it")
	}
}
