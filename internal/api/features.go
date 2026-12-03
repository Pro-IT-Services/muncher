package api

import (
	"context"
	"encoding/json"
	"net/http"

	"muncher/internal/domain"
)

// keyFeatures holds which optional parts of Muncher the server offers.
const keyFeatures = "features"

// Features are the parts of Muncher an admin can switch off for everyone.
// Requests (and Discover with them) have their own switch in the request
// settings. Everything is on until switched off.
type Features struct {
	// Issues: people report problems with titles, and admins answer them.
	Issues bool `json:"issues"`
	// Playlists: music playlists in the web app.
	Playlists bool `json:"playlists"`
	// Recommendations: personal picks on Home and "More like this" on
	// titles, from what each person watched.
	Recommendations bool `json:"recommendations"`
	// WatchOrderList: anime pages list the whole watch order, titles not in
	// the library included. A default (off): each person may choose
	// otherwise in their account (prefs.watchOrderList).
	WatchOrderList bool `json:"watchOrderList"`
	// AdminTwoFactor: administrators must turn on two-factor sign-in before
	// they may use the admin pages. Only the owner may switch it.
	AdminTwoFactor bool `json:"adminTwoFactor"`
}

func (s *server) loadFeatures(ctx context.Context) Features {
	f := Features{Issues: true, Playlists: true, Recommendations: true, AdminTwoFactor: true}
	if raw, err := s.Store.Settings().Get(ctx, keyFeatures); err == nil {
		_ = json.Unmarshal([]byte(raw), &f)
	}
	return f
}

func (s *server) getFeatures(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.loadFeatures(r.Context()))
}

func (s *server) putFeatures(w http.ResponseWriter, r *http.Request) {
	f := s.loadFeatures(r.Context())
	was := f.AdminTwoFactor
	if !decodeJSON(w, r, &f) {
		return
	}
	if f.AdminTwoFactor != was && principal(r).User.Role != domain.RoleOwner {
		writeError(w, http.StatusForbidden, "forbidden", "only the owner can change the two-factor requirement")
		return
	}
	b, _ := json.Marshal(f)
	if err := s.Store.Settings().Set(r.Context(), keyFeatures, string(b)); err != nil {
		s.internalError(w, "save features", err)
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "settings.features", "Features changed by "+p.User.Username, nil)
	writeJSON(w, http.StatusOK, f)
}

// feature closes a handler while its feature is switched off.
func (s *server) feature(on func(Features) bool, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !on(s.loadFeatures(r.Context())) {
			writeError(w, http.StatusNotFound, "feature_off", "this is switched off on this server")
			return
		}
		h(w, r)
	}
}

func issuesOn(f Features) bool    { return f.Issues }
func playlistsOn(f Features) bool { return f.Playlists }
