package library

import (
	"context"
	"errors"
	"os"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/fsroot"
)

// ErrOutsideLibrary means a catalogued path no longer lies inside its
// library's folders (a moved folder, or a symlink pointing elsewhere).
var ErrOutsideLibrary = errors.New("path outside its library folders")

// ResolveFile returns a present file's real path (symlinks resolved) after
// checking it lies inside one of its library's (also resolved) folders, so
// a stale or tampered row can never open an arbitrary path.
//
// The check opens the file through an os.Root of the library folder. Callers
// that read the bytes themselves should use OpenFile and keep that handle:
// a path can be swapped for a symlink after it was checked.
func ResolveFile(ctx context.Context, store db.Store, f *domain.MediaFile) (string, error) {
	fh, real, err := OpenFile(ctx, store, f)
	if err != nil {
		return "", err
	}
	fh.Close()
	return real, nil
}

// OpenFile opens a present catalogue file through an os.Root of the library
// folder that holds it and returns the handle with the file's real path.
func OpenFile(ctx context.Context, store db.Store, f *domain.MediaFile) (*os.File, string, error) {
	if f.MissingSince != nil {
		return nil, "", db.ErrNotFound
	}
	lib, err := store.Libraries().Get(ctx, f.LibraryID)
	if err != nil {
		return nil, "", err
	}
	return OpenIn(lib.Paths, f.Path)
}

// OpenIn opens p if its real path lies inside one of roots, through os.Root
// (see fsroot.OpenIn).
func OpenIn(roots []string, p string) (*os.File, string, error) {
	fh, real, err := fsroot.OpenIn(roots, p)
	switch {
	case errors.Is(err, fsroot.ErrMissing):
		return nil, "", db.ErrNotFound
	case err != nil:
		return nil, "", ErrOutsideLibrary
	}
	return fh, real, nil
}

// InsideAny reports whether the real path of p lies inside one of roots.
func InsideAny(roots []string, p string) bool {
	fh, _, err := OpenIn(roots, p)
	if err != nil {
		return false
	}
	fh.Close()
	return true
}
