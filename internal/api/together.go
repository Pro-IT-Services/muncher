package api

import (
	"errors"
	"net/http"

	"muncher/internal/together"
)

func (s *server) togetherError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, together.ErrNoGroup):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, together.ErrNoMember):
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, together.ErrBadAction):
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, together.ErrFull):
		writeError(w, http.StatusConflict, "full", err.Error())
	default:
		s.internalError(w, "watch together", err)
	}
}

func displayName(r *http.Request) string {
	u := principal(r).User
	if u.DisplayName != "" {
		return u.DisplayName
	}
	return u.Username
}

func (s *server) createTogether(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ItemID     string `json:"itemId"`
		PositionMs int64  `json:"positionMs"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	it, err := s.Store.Items().Get(r.Context(), req.ItemID)
	if err == nil {
		var vis bool
		vis, err = s.itemVisible(r.Context(), r, it.ID)
		if err == nil && !vis {
			notVisible(w)
			return
		}
	}
	if err != nil {
		s.libraryError(w, "get item", err)
		return
	}
	if !it.Kind.Playable() {
		writeError(w, http.StatusUnprocessableEntity, "not_playable", "only movies and episodes can be watched together")
		return
	}
	st, member, err := s.Together.Create(principal(r).User.ID, displayName(r), it.ID, req.PositionMs)
	if err != nil {
		s.togetherError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"memberId": member, "group": st})
}

// togetherScoped checks the group exists and its title is one the user may
// see: a link to a group is no way round age limits or library access.
func (s *server) togetherScoped(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		item, err := s.Together.ItemOf(r.PathValue("id"))
		if err != nil {
			s.togetherError(w, err)
			return
		}
		vis, err := s.itemVisible(r.Context(), r, item)
		if err != nil {
			s.internalError(w, "watch together", err)
			return
		}
		if !vis {
			s.togetherError(w, together.ErrNoGroup)
			return
		}
		h(w, r)
	}
}

func (s *server) getTogether(w http.ResponseWriter, r *http.Request) {
	st, err := s.Together.Get(r.PathValue("id"))
	if err != nil {
		s.togetherError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *server) joinTogether(w http.ResponseWriter, r *http.Request) {
	st, member, err := s.Together.Join(r.PathValue("id"), principal(r).User.ID, displayName(r))
	if err != nil {
		s.togetherError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"memberId": member, "group": st})
}

func (s *server) commandTogether(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MemberID   string `json:"memberId"`
		Action     string `json:"action"`
		PositionMs int64  `json:"positionMs"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	st, err := s.Together.Command(r.PathValue("id"), principal(r).User.ID, req.MemberID, req.Action, req.PositionMs)
	if err != nil {
		s.togetherError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *server) leaveTogether(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MemberID string `json:"memberId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.Together.Leave(r.PathValue("id"), principal(r).User.ID, req.MemberID); err != nil {
		s.togetherError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
