package installer

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

// unpack writes the commands in bins from a release asset to dir. The asset is
// an archive, a compressed program, or the program itself; assetName tells.
func unpack(file, assetName string, bins []string, dir string) error {
	name := strings.ToLower(assetName)
	for short, long := range map[string]string{".tgz": ".tar.gz", ".txz": ".tar.xz", ".tbz2": ".tar.bz2", ".tbz": ".tar.bz2", ".tzst": ".tar.zst"} {
		if base, ok := strings.CutSuffix(name, short); ok {
			name = base + long
		}
	}
	if strings.HasSuffix(name, ".zip") {
		return unzip(file, bins, dir)
	}
	stem, compression := name, ""
	for _, c := range []string{".gz", ".xz", ".bz2", ".zst"} {
		if s, ok := strings.CutSuffix(name, c); ok {
			stem, compression = s, c
		}
	}
	open := func() (io.ReadCloser, error) { return decompress(file, compression) }
	if strings.HasSuffix(stem, ".tar") {
		return untar(open, bins, dir)
	}

	if len(bins) != 1 {
		return fmt.Errorf("%s is a single file, and can't be all of %s", assetName, strings.Join(bins, ", "))
	}
	r, err := open()
	if err != nil {
		return err
	}
	defer r.Close() //nolint:errcheck
	return writeProgram(r, filepath.Join(dir, bins[0]))
}

type readCloser struct {
	io.Reader
	io.Closer
}

func decompress(file, compression string) (io.ReadCloser, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	var r io.Reader = f
	switch compression {
	case ".gz":
		r, err = gzip.NewReader(f)
	case ".xz":
		r, err = xz.NewReader(f)
	case ".bz2":
		r = bzip2.NewReader(f)
	case ".zst":
		var z *zstd.Decoder
		if z, err = zstd.NewReader(f, zstd.WithDecoderConcurrency(1)); err == nil {
			r = z.IOReadCloser()
		}
	}
	if err != nil {
		f.Close() //nolint:errcheck
		return nil, err
	}
	return readCloser{r, f}, nil
}

// picks finds the programs in a list of files. The same name can also be a
// folder's completion script or docs, so an executable wins over other files,
// and then the one with the shortest path.
type picks struct {
	bins  []string
	found map[string]picked // by command
	first string            // for the error
}

type picked struct {
	path       string
	executable bool
}

func (p *picks) add(name string, mode fs.FileMode) {
	if p.found == nil {
		p.found = map[string]picked{}
	}
	if p.first == "" {
		p.first = name
	}
	base := path.Base(name)
	for _, bin := range p.bins {
		if base != bin && strings.TrimSuffix(base, ".exe") != bin {
			continue
		}
		this, best := picked{name, mode&0o111 != 0}, p.found[bin]
		better := this.executable && !best.executable ||
			this.executable == best.executable && strings.Count(this.path, "/") < strings.Count(best.path, "/")
		if best.path == "" || better {
			p.found[bin] = this
		}
	}
}

func (p *picks) check() error {
	for _, bin := range p.bins {
		if p.found[bin].path != "" {
			continue
		}
		if p.first == "" {
			return fmt.Errorf("binary %q not found in archive", bin)
		}
		return fmt.Errorf("binary %q not found in archive (first entry: %s)", bin, p.first)
	}
	return nil
}

// write saves one file of the archive if it's among the picks.
func (p *picks) write(name string, r io.Reader, dir string) error {
	for bin, f := range p.found {
		if f.path == name {
			if err := writeProgram(r, filepath.Join(dir, bin)); err != nil {
				return err
			}
		}
	}
	return nil
}

func untar(open func() (io.ReadCloser, error), bins []string, dir string) error {
	each := func(do func(*tar.Header, io.Reader) error) error {
		r, err := open()
		if err != nil {
			return err
		}
		defer r.Close() //nolint:errcheck
		tr := tar.NewReader(r)
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if h.Typeflag == tar.TypeReg {
				if err := do(h, tr); err != nil {
					return err
				}
			}
		}
	}
	p := &picks{bins: bins}
	if err := each(func(h *tar.Header, _ io.Reader) error { p.add(h.Name, h.FileInfo().Mode()); return nil }); err != nil {
		return err
	}
	if err := p.check(); err != nil {
		return err
	}
	return each(func(h *tar.Header, r io.Reader) error { return p.write(h.Name, r, dir) })
}

func unzip(file string, bins []string, dir string) error {
	r, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer r.Close() //nolint:errcheck
	p := &picks{bins: bins}
	for _, f := range r.File {
		if f.Mode().IsRegular() {
			p.add(f.Name, f.Mode())
		}
	}
	if err := p.check(); err != nil {
		return err
	}
	for _, f := range r.File {
		if !f.Mode().IsRegular() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = p.write(f.Name, rc, dir)
		rc.Close() //nolint:errcheck
		if err != nil {
			return err
		}
	}
	return nil
}

// writeProgram copies r into an executable file. The deferred Close error is
// captured because that's where ENOSPC and other late write failures surface:
// without it, a full disk would leave a truncated program that counts as
// installed.
func writeProgram(r io.Reader, dest string) (err error) {
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("closing %s: %w", dest, cerr)
		}
	}()
	if _, err = io.Copy(out, r); err != nil {
		return err
	}
	return out.Chmod(0o755) // whatever the umask
}
