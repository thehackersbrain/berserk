package registry

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"

	"gopkg.in/yaml.v3"
)

// ErrBerserkTooOld means the catalog uses something only a newer berserk knows.
var ErrBerserkTooOld = errors.New("update berserk first: sudo pacman -Syu")

// CheckVersion reads min_berserk from catalog.yaml, the oldest berserk that can
// use the catalog in dir, and compares it with version. Call it before LoadDir,
// which may not get through a catalog that's too new.
func CheckVersion(dir, version string) error {
	path := filepath.Join(dir, "catalog.yaml")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	var meta struct {
		MinBerserk string `yaml:"min_berserk"`
	}
	if err := yaml.Unmarshal(data, &meta); err != nil {
		return fmt.Errorf("parsing %s: %w", path, err)
	}
	if meta.MinBerserk == "" {
		return nil
	}
	want, ok := parseVersion(meta.MinBerserk)
	if !ok {
		return fmt.Errorf("%s: min_berserk %q isn't a version like 0.8.0", path, meta.MinBerserk)
	}
	have, ok := parseVersion(version)
	if !ok {
		return nil // a build without a proper version, by someone who knows what it can do
	}
	if want[3] == final {
		// 0.8.0rc1 has what the catalog wants from 0.8.0, and testers need both.
		have[3] = final
	}
	if slices.Compare(have[:], want[:]) < 0 {
		return fmt.Errorf("the tools catalog needs berserk %s or newer, and this is %s; %w", meta.MinBerserk, version, ErrBerserkTooOld)
	}
	return nil
}

var versionRE = regexp.MustCompile(`^v?(\d+)\.(\d+)(?:\.(\d+))?(?:-?rc\.?(\d+))?$`)

// final is the release candidate number of a finished release: after them all.
const final = math.MaxInt

// parseVersion splits 0.8.0rc1 into 0, 8, 0 and 1.
func parseVersion(s string) (v [4]int, ok bool) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return v, false
	}
	v[3] = final
	for i, part := range m[1:] {
		if part == "" {
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}
