package library

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// ErrOutsideLibrary means a catalogued path no longer lies inside its
// library's folders (a moved folder, or a symlink pointing elsewhere).
var ErrOutsideLibrary = errors.New("path outside its library folders")

// ResolveFile returns a present file's real path (symlinks resolved) after
// checking it lies inside one of its library's (also resolved) folders, so
// a stale or tampered row can never open an arbitrary path.
func ResolveFile(ctx context.Context, store db.Store, f *domain.MediaFile) (string, error) {
	if f.MissingSince != nil {
		return "", db.ErrNotFound
	}
	lib, err := store.Libraries().Get(ctx, f.LibraryID)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(f.Path)
	if err != nil {
		return "", db.ErrNotFound
	}
	for _, root := range lib.Paths {
		rr, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		if real == rr || strings.HasPrefix(real, strings.TrimSuffix(rr, string(filepath.Separator))+string(filepath.Separator)) {
			return real, nil
		}
	}
	return "", ErrOutsideLibrary
}
