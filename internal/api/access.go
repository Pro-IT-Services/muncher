package api

import (
	"context"
	"errors"
	"net/http"

	"muncher/internal/db"
)

// Access checks. Every route that serves something belonging to a library
// names what its {id} refers to; the check answers 404 when the viewer may
// not see it (no access to the library, or above their age limit), so it
// does not reveal that the thing exists. Admins see everything.

func notVisible(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "not_found", "not found")
}

func (s *server) isAdmin(r *http.Request) bool { return principal(r).User.Role.IsAdmin() }

func (s *server) itemVisible(ctx context.Context, r *http.Request, itemID string) (bool, error) {
	if s.isAdmin(r) {
		return true, nil
	}
	return s.Store.Items().Visible(ctx, principal(r).User.ID, itemID)
}

// scoped wraps a handler with a visibility check of the {id} path value,
// resolved to an item (or a library) by find.
func (s *server) scoped(find func(*http.Request, string) (item, library string, err error), h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.isAdmin(r) {
			h(w, r)
			return
		}
		item, lib, err := find(r, r.PathValue("id"))
		switch {
		case errors.Is(err, db.ErrNotFound):
			notVisible(w)
			return
		case err != nil:
			s.internalError(w, "access check", err)
			return
		}
		var ok bool
		if item != "" {
			ok, err = s.Store.Items().Visible(r.Context(), principal(r).User.ID, item)
		} else {
			ok, err = s.Store.Users().LibraryVisible(r.Context(), principal(r).User.ID, lib)
		}
		if err != nil {
			s.internalError(w, "access check", err)
			return
		}
		if !ok {
			notVisible(w)
			return
		}
		h(w, r)
	}
}

func (s *server) libraryScoped(h http.HandlerFunc) http.HandlerFunc {
	return s.scoped(func(r *http.Request, id string) (string, string, error) {
		if _, err := s.Store.Libraries().Get(r.Context(), id); err != nil {
			return "", "", err
		}
		return "", id, nil
	}, h)
}

func (s *server) itemScoped(h http.HandlerFunc) http.HandlerFunc {
	return s.scoped(func(_ *http.Request, id string) (string, string, error) { return id, "", nil }, h)
}

func (s *server) versionItem(ctx context.Context, versionID string) (string, error) {
	v, err := s.Store.Media().GetVersion(ctx, versionID)
	if err != nil {
		return "", err
	}
	return v.ItemID, nil
}

func (s *server) versionScoped(h http.HandlerFunc) http.HandlerFunc {
	return s.scoped(func(r *http.Request, id string) (string, string, error) {
		item, err := s.versionItem(r.Context(), id)
		return item, "", err
	}, h)
}

func (s *server) fileScoped(h http.HandlerFunc) http.HandlerFunc {
	return s.scoped(func(r *http.Request, id string) (string, string, error) {
		f, err := s.Store.Media().GetFile(r.Context(), id)
		if err != nil {
			return "", "", err
		}
		item, err := s.versionItem(r.Context(), f.VersionID)
		return item, "", err
	}, h)
}

func (s *server) streamScoped(h http.HandlerFunc) http.HandlerFunc {
	return s.scoped(func(r *http.Request, id string) (string, string, error) {
		st, err := s.Store.Media().GetStream(r.Context(), id)
		if err != nil {
			return "", "", err
		}
		f, err := s.Store.Media().GetFile(r.Context(), st.FileID)
		if err != nil {
			return "", "", err
		}
		item, err := s.versionItem(r.Context(), f.VersionID)
		return item, "", err
	}, h)
}

func (s *server) collectionScoped(h http.HandlerFunc) http.HandlerFunc {
	return s.scoped(func(r *http.Request, id string) (string, string, error) {
		c, err := s.Store.Metadata().GetCollection(r.Context(), id)
		if err != nil {
			return "", "", err
		}
		return "", c.LibraryID, nil
	}, h)
}

// imageScoped: item artwork follows the item, collection artwork the
// collection's library; portraits of people are not restricted.
func (s *server) imageScoped(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.isAdmin(r) {
			h(w, r)
			return
		}
		img, err := s.Store.Metadata().GetImage(r.Context(), r.PathValue("id"))
		if err != nil {
			notVisible(w)
			return
		}
		ok := img.PersonID != ""
		switch {
		case img.ItemID != "":
			ok, err = s.Store.Items().Visible(r.Context(), principal(r).User.ID, img.ItemID)
		case img.CollectionID != "":
			var c, cerr = s.Store.Metadata().GetCollection(r.Context(), img.CollectionID)
			if cerr == nil {
				ok, err = s.Store.Users().LibraryVisible(r.Context(), principal(r).User.ID, c.LibraryID)
			}
		}
		if err != nil {
			s.internalError(w, "access check", err)
			return
		}
		if !ok {
			notVisible(w)
			return
		}
		h(w, r)
	}
}
