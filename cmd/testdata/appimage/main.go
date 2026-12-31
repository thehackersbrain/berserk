// A stand-in for an AppImage: a program with an archive of files at its end. It
// unpacks those that fit a pattern, like the real ones do.
package main

import (
	"archive/zip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func main() {
	self, err := os.Executable()
	check(err)
	files, err := zip.OpenReader(self)
	check(err)
	if len(os.Args) < 3 || os.Args[1] != "--appimage-extract" {
		version, err := files.Open("version")
		check(err)
		b, err := io.ReadAll(version)
		check(err)
		fmt.Println("running", string(b))
		return
	}
	if _, err := files.Open("broken"); err == nil {
		fmt.Fprintln(os.Stderr, "Failed to open squashfs image")
		os.Exit(1)
	}
	pattern := regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(os.Args[2]), `\*`, ".*") + "$")
	for _, f := range files.File {
		if !pattern.MatchString(f.Name) {
			continue
		}
		dest := filepath.Join("squashfs-root", f.Name)
		check(os.MkdirAll(filepath.Dir(dest), 0o755))
		r, err := f.Open()
		check(err)
		b, err := io.ReadAll(r)
		check(err)
		os.Remove(dest) //nolint:errcheck
		if f.Mode()&fs.ModeSymlink != 0 {
			check(os.Symlink(string(b), dest))
		} else {
			check(os.WriteFile(dest, b, 0o600))
		}
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
