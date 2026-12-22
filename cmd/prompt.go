package cmd

import (
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// Variables so tests can answer prompts without a terminal.
var (
	promptIn      io.Reader = os.Stdin
	isInteractive           = hasTerminal
)

// hasTerminal reports whether there's a terminal to ask on. It uses a real
// TTY check: /dev/null is a character device too.
func hasTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// confirm asks a yes/no question. No answer (EOF) means no; just pressing
// enter means def.
func confirm(in io.Reader, question string, def bool) bool {
	hint := "[y/N]"
	if def {
		hint = "[Y/n]"
	}
	fmt.Printf("%s %s ", question, hint)

	// Read byte by byte: a buffered reader would swallow input meant for the
	// pacman or paru that runs next.
	var line []byte
	buf := make([]byte, 1)
	for {
		n, err := in.Read(buf)
		if n == 1 && buf[0] == '\n' {
			break
		}
		line = append(line, buf[:n]...)
		if err != nil {
			fmt.Println()
			if len(line) == 0 {
				return false
			}
			break
		}
	}
	switch strings.ToLower(strings.TrimSpace(string(line))) {
	case "y", "yes":
		return true
	case "":
		return def
	}
	return false
}
