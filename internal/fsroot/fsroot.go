// Package fsroot opens files that must stay inside a set of folders, through
// os.Root, so a path component swapped for a symlink (or, on Windows, a
// junction) after a check cannot lead the open outside those folders.
package fsroot

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ErrOutside means the path does not lie inside any of the folders.
var ErrOutside = errors.New("path outside its library folders")

// ErrMissing means the path does not exist (or cannot be resolved).
var ErrMissing = errors.New("file not available")

// OpenIn opens p if its real path lies inside one of roots, and returns the
// handle with the real path. The open goes through os.Root of that folder,
// which refuses any link leading outside it at the moment of opening.
func OpenIn(roots []string, p string) (*os.File, string, error) {
	return openIn(roots, p, os.O_RDONLY)
}

// ErrNotRegular means the path is not an ordinary file (a named pipe, a
// device, a folder).
var ErrNotRegular = errors.New("not a regular file")

// OpenRegularIn is OpenIn for files that are only read as data and may be
// named by anyone with write access to a library folder (lyrics beside a
// song, a book file): the open does not block on a named pipe, and what was
// opened is checked, on the handle, to be an ordinary file.
func OpenRegularIn(roots []string, p string) (*os.File, string, error) {
	fh, real, err := openIn(roots, p, os.O_RDONLY|nonBlock)
	if err != nil {
		return nil, "", err
	}
	if fi, err := fh.Stat(); err != nil || !fi.Mode().IsRegular() {
		fh.Close()
		return nil, "", ErrNotRegular
	}
	return fh, real, nil
}

// OpenRegular opens a file named by an absolute path for reading, without
// waiting on a named pipe, and checks on the handle that it is an ordinary
// file. It is for files an administrator names outside the library
// folders (a database to import from).
func OpenRegular(p string) (*os.File, error) {
	if !filepath.IsAbs(p) {
		return nil, ErrMissing
	}
	fh, err := os.OpenFile(p, os.O_RDONLY|nonBlock, 0)
	if err != nil {
		return nil, ErrMissing
	}
	if fi, err := fh.Stat(); err != nil || !fi.Mode().IsRegular() {
		fh.Close()
		return nil, ErrNotRegular
	}
	return fh, nil
}

func openIn(roots []string, p string, flag int) (*os.File, string, error) {
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return nil, "", ErrMissing
	}
	for _, root := range roots {
		rel, rr, ok := Rel(root, real)
		if !ok {
			continue
		}
		rt, err := os.OpenRoot(rr)
		if err != nil {
			continue
		}
		fh, err := rt.OpenFile(rel, flag, 0)
		rt.Close()
		if err != nil {
			return nil, "", ErrOutside
		}
		return fh, real, nil
	}
	return nil, "", ErrOutside
}

// Rel returns real relative to root (resolved), if it lies inside it.
func Rel(root, real string) (rel, resolvedRoot string, ok bool) {
	rr, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", false
	}
	if real != rr && !strings.HasPrefix(real, strings.TrimSuffix(rr, string(filepath.Separator))+string(filepath.Separator)) {
		return "", "", false
	}
	rel, err = filepath.Rel(rr, real)
	if err != nil || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", false
	}
	return rel, rr, true
}

// Pinned is a file handed to a child process as an inherited descriptor, so
// the child reads exactly the file that was checked.
type Pinned struct {
	File *os.File
	// Path is what the child opens: /dev/fd/3 where the system offers it,
	// otherwise the checked real path.
	Path string
}

// Pin opens p inside roots for a child process. Set cmd.ExtraFiles to
// p.Extra() and close the handle once the child has started.
func Pin(roots []string, p string) (*Pinned, error) {
	fh, real, err := OpenIn(roots, p)
	if err != nil {
		return nil, err
	}
	st, err := fh.Stat()
	if err != nil || !st.Mode().IsRegular() || runtime.GOOS == "windows" {
		// Folders (a Blu-ray disc) and Windows have no descriptor path: the
		// child opens the checked real path.
		fh.Close()
		if err != nil {
			return nil, ErrMissing
		}
		return &Pinned{Path: real}, nil
	}
	return &Pinned{File: fh, Path: "/dev/fd/3"}, nil
}

// Extra returns the descriptors to pass as cmd.ExtraFiles (fd 3 onwards).
func (p *Pinned) Extra() []*os.File {
	if p == nil || p.File == nil {
		return nil
	}
	return []*os.File{p.File}
}

// Close releases the parent's handle.
func (p *Pinned) Close() {
	if p != nil && p.File != nil {
		p.File.Close()
	}
}
