// Package distro checks that berserk runs on Arch Linux or a distro based on
// it, the only systems it supports.
package distro

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// osReleasePath and archReleasePath are variables only so the end-to-end
// tests can link a binary against fixtures (-ldflags -X) and run on a CI
// machine that isn't Arch.
var (
	osReleasePath = "/etc/os-release"
	// archReleasePath is an empty marker file from Arch's `filesystem`
	// package. It covers derivatives whose os-release has no ID_LIKE=arch.
	archReleasePath = "/etc/arch-release"
)

// ErrUnsupported is returned by Check on anything that isn't Arch-based.
var ErrUnsupported = errors.New("unsupported distro")

// Check returns nil on Arch and Arch-based systems, and otherwise an error
// (wrapping ErrUnsupported) that names the detected system.
func Check() error {
	return check(osReleasePath, archReleasePath)
}

func check(osRelease, archRelease string) error {
	fields := map[string]string{}
	f, err := os.Open(osRelease)
	switch {
	case err == nil:
		defer f.Close() //nolint:errcheck
		fields = parseFields(f)
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("detecting the distro: %w", err)
	}

	if isArch(fields["ID"], fields["ID_LIKE"]) {
		return nil
	}
	if _, err := os.Stat(archRelease); err == nil {
		return nil
	}

	name := fields["PRETTY_NAME"]
	if name == "" {
		name = fields["ID"]
	}
	if name == "" {
		name = "an unknown system"
	}
	return fmt.Errorf("%w: this is %s, and berserk only supports Arch Linux and Arch-based distros", ErrUnsupported, name)
}

func parseFields(r io.Reader) map[string]string {
	fields := map[string]string{}
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		key, val, ok := strings.Cut(scanner.Text(), "=")
		if !ok {
			continue
		}
		fields[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(val), `"'`)
	}
	return fields
}

func isArch(id, idLike string) bool {
	id = strings.ToLower(id)
	return id == "arch" || id == "berserkarch" ||
		slices.Contains(strings.Fields(strings.ToLower(idLike)), "arch")
}
