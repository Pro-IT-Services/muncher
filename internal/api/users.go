package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"muncher/internal/auth"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/forwarded"
	"muncher/internal/lang"
	"muncher/internal/metadata"
	"muncher/internal/notify"
	"muncher/internal/playback"
	"muncher/internal/playback/decision"
	"muncher/internal/ratings"
)

// ── admin: users ─────────────────────────────────────────────────────────

type adminUserJSON struct {
	ID               string   `json:"id"`
	Username         string   `json:"username"`
	DisplayName      string   `json:"displayName"`
	Role             string   `json:"role"`
	Disabled         bool     `json:"disabled"`
	AllLibraries     bool     `json:"allLibraries"`
	LibraryIDs       []string `json:"libraryIds"`
	MaxAge           *int     `json:"maxAge"`
	MaxContentRating string   `json:"maxContentRating,omitempty"`
	BlockUnrated     bool     `json:"blockUnrated"`
	// Ceilings on streaming quality at home and outside; "" for none.
	MaxQualityHome string     `json:"maxQualityHome"`
	MaxQualityAway string     `json:"maxQualityAway"`
	CreatedAt      time.Time  `json:"createdAt"`
	LastLoginAt    *time.Time `json:"lastLoginAt,omitempty"`
	Devices        int        `json:"devices"`
	TwoFactor      bool       `json:"twoFactor"`
}

func (s *server) adminUser(r *http.Request, u *domain.User) (adminUserJSON, error) {
	libs, err := s.Store.Users().Libraries(r.Context(), u.ID)
	if err != nil {
		return adminUserJSON{}, err
	}
	devs, err := s.Store.Devices().ListByUser(r.Context(), u.ID)
	if err != nil {
		return adminUserJSON{}, err
	}
	return adminUserJSON{u.ID, u.Username, u.DisplayName, string(u.Role), u.Disabled, u.AllLibraries, libs, u.MaxAge,
		u.MaxContentRating, u.BlockUnrated, u.MaxQualityHome, u.MaxQualityAway, u.CreatedAt, u.LastLoginAt, len(devs), s.Auth.HasTOTP(r.Context(), u.ID)}, nil
}

func (s *server) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.Users().List(r.Context())
	if err != nil {
		s.internalError(w, "list users", err)
		return
	}
	out := make([]adminUserJSON, 0, len(users))
	for _, u := range users {
		j, err := s.adminUser(r, u)
		if err != nil {
			s.internalError(w, "user details", err)
			return
		}
		out = append(out, j)
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out, "ageLimits": ratings.Limits})
}

// userChange is what an admin may set. Absent fields are left alone.
type userChange struct {
	Username     *string   `json:"username"` // creation only
	Password     *string   `json:"password"`
	DisplayName  *string   `json:"displayName"`
	Role         *string   `json:"role"`
	Disabled     *bool     `json:"disabled"`
	AllLibraries *bool     `json:"allLibraries"`
	LibraryIDs   *[]string `json:"libraryIds"`
	// MaxAge: a number sets the limit; null removes it; absent keeps it.
	MaxAge       json.RawMessage `json:"maxAge"`
	BlockUnrated *bool           `json:"blockUnrated"`
	// MaxQualityHome and MaxQualityAway: a level of the quality list, or "" for
	// none; absent keeps it.
	MaxQualityHome *string `json:"maxQualityHome"`
	MaxQualityAway *string `json:"maxQualityAway"`
}

func changeError(w http.ResponseWriter, status int, msg string) {
	code := "forbidden"
	if status == http.StatusUnprocessableEntity {
		code = "invalid"
	}
	writeError(w, status, code, msg)
}

// applyChange validates and applies a change. me is the admin making it.
func (s *server) applyChange(r *http.Request, me, u *domain.User, c userChange, creating bool) (libs []string, status int, msg string) {
	if c.DisplayName != nil {
		name := strings.TrimSpace(*c.DisplayName)
		if utf8.RuneCountInString(name) > 100 {
			return nil, http.StatusUnprocessableEntity, "the display name is too long"
		}
		u.DisplayName = name
	}
	if c.Role != nil {
		role := domain.Role(*c.Role)
		switch role {
		case domain.RoleAdmin, domain.RoleUser, domain.RoleChild:
		case domain.RoleOwner:
			return nil, http.StatusUnprocessableEntity, "there is only one owner; the role cannot be given"
		default:
			return nil, http.StatusUnprocessableEntity, "role must be admin, user or child"
		}
		if !creating && u.ID == me.ID && role != u.Role {
			return nil, http.StatusForbidden, "you cannot change your own role"
		}
		if u.Role == domain.RoleOwner && role != domain.RoleOwner {
			return nil, http.StatusForbidden, "the owner's role cannot be changed"
		}
		// Making or unmaking admins is the owner's decision.
		if (role == domain.RoleAdmin || u.Role == domain.RoleAdmin) && role != u.Role && me.Role != domain.RoleOwner {
			return nil, http.StatusForbidden, "only the owner can make or remove admins"
		}
		u.Role = role
	}
	if c.Disabled != nil && *c.Disabled != u.Disabled {
		if u.ID == me.ID || u.Role == domain.RoleOwner {
			return nil, http.StatusForbidden, "the owner and your own account cannot be disabled"
		}
		u.Disabled = *c.Disabled
	}
	if c.AllLibraries != nil {
		u.AllLibraries = *c.AllLibraries
	}
	if len(c.MaxAge) > 0 {
		if string(c.MaxAge) == "null" {
			u.MaxAge, u.MaxContentRating = nil, ""
		} else {
			var age int
			if err := json.Unmarshal(c.MaxAge, &age); err != nil || age < 0 || age > 21 {
				return nil, http.StatusUnprocessableEntity, "the age limit must be 0 to 21, or null for none"
			}
			u.MaxAge = &age
			u.MaxContentRating = ""
			for _, l := range ratings.Limits {
				if l.Age == age {
					u.MaxContentRating = l.Label
				}
			}
		}
	}
	if c.BlockUnrated != nil {
		u.BlockUnrated = *c.BlockUnrated
	}
	for _, q := range []struct {
		v   *string
		dst *string
	}{{c.MaxQualityHome, &u.MaxQualityHome}, {c.MaxQualityAway, &u.MaxQualityAway}} {
		if q.v == nil {
			continue
		}
		if !decision.ValidLevel(*q.v) {
			return nil, http.StatusUnprocessableEntity, "a quality limit is original, 1080p, 720p, 720p-low or 480p, or empty for none"
		}
		*q.dst = *q.v
	}
	if c.LibraryIDs != nil {
		all, err := s.Store.Libraries().List(r.Context())
		if err != nil {
			return nil, http.StatusInternalServerError, "libraries"
		}
		for _, id := range *c.LibraryIDs {
			if !slices.ContainsFunc(all, func(l *domain.Library) bool { return l.ID == id }) {
				return nil, http.StatusUnprocessableEntity, "unknown library " + id
			}
			if !slices.Contains(libs, id) {
				libs = append(libs, id)
			}
		}
		if libs == nil {
			libs = []string{}
		}
	}
	// Admins' limits would have no effect; keep them clean.
	if u.Role.IsAdmin() {
		u.AllLibraries, u.MaxAge, u.MaxContentRating, u.BlockUnrated = true, nil, "", false
		u.MaxQualityHome, u.MaxQualityAway = "", ""
	}
	return libs, 0, ""
}

func (s *server) createUser(w http.ResponseWriter, r *http.Request) {
	var c userChange
	if !decodeJSON(w, r, &c) {
		return
	}
	me := principal(r).User
	if c.Username == nil || c.Password == nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "username and password are required")
		return
	}
	name := strings.TrimSpace(*c.Username)
	if err := domain.ValidateUsername(name); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	if err := auth.ValidatePassword(*c.Password, name); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	if c.Role == nil {
		role := string(domain.RoleUser)
		c.Role = &role
	}
	u := &domain.User{ID: db.NewID(), Username: name, DisplayName: name, Role: domain.RoleUser, AllLibraries: true, CreatedAt: db.Now()}
	libs, status, msg := s.applyChange(r, me, u, c, true)
	if status != 0 {
		changeError(w, status, msg)
		return
	}
	hash, err := auth.HashPassword(*c.Password)
	if err != nil {
		s.internalError(w, "hash password", err)
		return
	}
	u.PasswordHash = hash
	err = s.Store.InTx(r.Context(), func(tx db.Repos) error {
		if err := tx.Users().Create(r.Context(), u); err != nil {
			return err
		}
		if u.MaxQualityHome != "" || u.MaxQualityAway != "" {
			if err := tx.Users().SetMaxQuality(r.Context(), u.ID, u.MaxQualityHome, u.MaxQualityAway); err != nil {
				return err
			}
		}
		if libs != nil {
			return tx.Users().SetLibraries(r.Context(), u.ID, libs)
		}
		return nil
	})
	if errors.Is(err, db.ErrConflict) {
		writeError(w, http.StatusConflict, "conflict", "that username is taken")
		return
	}
	if err != nil {
		s.internalError(w, "create user", err)
		return
	}
	s.Activity.Add(r.Context(), me.ID, "info", "user.created", me.Username+" created the account "+u.Username, map[string]any{"user": u.ID})
	j, _ := s.adminUser(r, u)
	writeJSON(w, http.StatusCreated, j)
}

func (s *server) updateUser(w http.ResponseWriter, r *http.Request) {
	var c userChange
	if !decodeJSON(w, r, &c) {
		return
	}
	if c.Username != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "usernames cannot be changed")
		return
	}
	me := principal(r).User
	u, ok := s.managedUser(w, r)
	if !ok {
		return
	}
	var err error
	// What the change is authorized against: if the owner changes this
	// account's role or disabled flag meanwhile, the write is refused rather
	// than putting the old values back.
	loadedRole, wasDisabled := u.Role, u.Disabled
	libs, status, msg := s.applyChange(r, me, u, c, false)
	if status != 0 {
		changeError(w, status, msg)
		return
	}
	var hash string
	if c.Password != nil && u.ID == me.ID {
		// Your own password needs your current one: /me/password.
		writeError(w, http.StatusForbidden, "forbidden", "change your own password under Your account; it asks for the current one")
		return
	}
	if c.Password != nil {
		if err := auth.ValidatePassword(*c.Password, u.Username); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		if hash, err = auth.HashPassword(*c.Password); err != nil {
			s.internalError(w, "hash password", err)
			return
		}
	}
	var unlinked, revoked int64
	err = s.Store.InTx(r.Context(), func(tx db.Repos) error {
		// The caller must still hold the role this request was authorized with.
		caller, err := tx.Users().Get(r.Context(), me.ID)
		if err != nil || caller.Disabled || caller.Role != me.Role {
			return db.ErrConflict
		}
		if err := tx.Users().UpdateIf(r.Context(), u, loadedRole, wasDisabled); err != nil {
			return err
		}
		if err := tx.Users().SetMaxQuality(r.Context(), u.ID, u.MaxQualityHome, u.MaxQualityAway); err != nil {
			return err
		}
		if libs != nil {
			if err := tx.Users().SetLibraries(r.Context(), u.ID, libs); err != nil {
				return err
			}
		}
		if hash != "" {
			if err := tx.Users().SetPasswordHash(r.Context(), u.ID, hash); err != nil {
				return err
			}
			// A reset takes the account back: its single sign-on links go too,
			// and app passwords handed out under the old password with them.
			if unlinked, err = tx.OIDC().DeleteUserIdentities(r.Context(), u.ID); err != nil {
				return err
			}
			if revoked, err = tx.AppPasswords().DeleteByUser(r.Context(), u.ID); err != nil {
				return err
			}
		}
		// Disabling or a new password signs the account out everywhere.
		if (u.Disabled && !wasDisabled) || hash != "" {
			return tx.Tokens().RevokeForUser(r.Context(), u.ID, db.Now())
		}
		return nil
	})
	if errors.Is(err, db.ErrConflict) {
		writeError(w, http.StatusConflict, "conflict", "the account was changed meanwhile; reload and try again")
		return
	}
	if err != nil {
		s.internalError(w, "update user", err)
		return
	}
	s.Activity.Add(r.Context(), me.ID, "info", "user.updated", me.Username+" changed the account "+u.Username, map[string]any{"user": u.ID})
	s.noteUnlinked(r.Context(), u, me, unlinked, "an admin set a new password")
	if revoked > 0 {
		s.Activity.Add(r.Context(), me.ID, "info", "auth.app_password_revoked",
			fmt.Sprintf("%s's app passwords (%d) revoked: %s reset the password", u.Username, revoked, me.Username), map[string]any{"user": u.ID})
	}
	j, err := s.adminUser(r, u)
	if err != nil {
		s.internalError(w, "user details", err)
		return
	}
	writeJSON(w, http.StatusOK, j)
}

func (s *server) deleteUser(w http.ResponseWriter, r *http.Request) {
	me := principal(r).User
	u, ok := s.managedUser(w, r)
	if !ok {
		return
	}
	if u.ID == me.ID || u.Role == domain.RoleOwner {
		writeError(w, http.StatusForbidden, "forbidden", "this account cannot be deleted by you")
		return
	}
	if err := s.Store.Users().Delete(r.Context(), u.ID); err != nil {
		s.libraryError(w, "delete user", err)
		return
	}
	s.Activity.Add(r.Context(), me.ID, "warn", "user.deleted", me.Username+" deleted the account "+u.Username, map[string]any{"user": u.ID})
	w.WriteHeader(http.StatusNoContent)
}

// managedUser loads the account in the path and checks the caller may
// manage it: admins do not manage the owner, and only the owner manages
// other admins. Everyone may manage their own account.
func (s *server) managedUser(w http.ResponseWriter, r *http.Request) (*domain.User, bool) {
	me := principal(r).User
	u, err := s.Store.Users().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get user", err)
		return nil, false
	}
	if u.ID != me.ID && (u.Role == domain.RoleOwner || (u.Role == domain.RoleAdmin && me.Role != domain.RoleOwner)) {
		writeError(w, http.StatusForbidden, "forbidden", "only the owner can manage this account")
		return nil, false
	}
	return u, true
}

func (s *server) userDevices(w http.ResponseWriter, r *http.Request) {
	u, ok := s.managedUser(w, r)
	if !ok {
		return
	}
	list, err := s.Store.Devices().ListByUser(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, "devices", err)
		return
	}
	type deviceJSON struct {
		ID         string    `json:"id"`
		Name       string    `json:"name"`
		Client     string    `json:"client"`
		Platform   string    `json:"platform"`
		LastSeenAt time.Time `json:"lastSeenAt"`
		LastIP     string    `json:"lastIp"`
	}
	out := []deviceJSON{}
	for _, d := range list {
		out = append(out, deviceJSON{d.ID, d.Name, d.Client, d.Platform, d.LastSeenAt, d.LastIP})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) deleteUserDevice(w http.ResponseWriter, r *http.Request) {
	u, ok := s.managedUser(w, r)
	if !ok {
		return
	}
	err := s.Store.Devices().Delete(r.Context(), r.PathValue("device"), u.ID)
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such device")
	case err != nil:
		s.internalError(w, "delete device", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// ── the signed-in user ───────────────────────────────────────────────────

func (s *server) updateMe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DisplayName *string `json:"displayName"`
		Language    *string `json:"language"`
		Nav         *Nav    `json:"nav"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	u := principal(r).User
	if req.Language != nil {
		code := lang.Of(*req.Language)
		if !lang.Valid(code) {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "choose one of the languages Muncher speaks")
			return
		}
		if code != u.Language {
			s.setUserLanguage(r.Context(), u, code)
		}
		u.Language = code
	}
	if req.DisplayName != nil {
		name := strings.TrimSpace(*req.DisplayName)
		if utf8.RuneCountInString(name) > 100 {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "the display name is too long")
			return
		}
		u.DisplayName = name
	}
	if req.Nav != nil {
		if len(req.Nav.Order) > 200 || len(req.Nav.Hidden) > 200 {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "too many places")
			return
		}
		for _, id := range append(append([]string{}, req.Nav.Order...), req.Nav.Hidden...) {
			if id == "" || len(id) > 80 {
				writeError(w, http.StatusUnprocessableEntity, "invalid", "a place id is empty or too long")
				return
			}
		}
		if req.Nav.Order == nil {
			req.Nav.Order = []string{}
		}
		if req.Nav.Hidden == nil {
			req.Nav.Hidden = []string{}
		}
		// Keep the other keys of the prefs object.
		all := map[string]any{}
		_ = json.Unmarshal([]byte(u.Prefs), &all)
		all["nav"] = req.Nav
		raw, _ := json.Marshal(all)
		if len(raw) > 16<<10 {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "preferences too large")
			return
		}
		if err := s.Store.Users().SetPrefs(r.Context(), u.ID, string(raw)); err != nil {
			s.internalError(w, "save top bar", err)
			return
		}
		u.Prefs = string(raw)
	}
	// Only the name: writing back the whole account as loaded at the start
	// of the request could undo a restriction an admin made meanwhile.
	if req.DisplayName == nil {
		writeJSON(w, http.StatusOK, toUserJSON(u))
		return
	}
	if err := s.Store.Users().SetDisplayName(r.Context(), u.ID, u.DisplayName); err != nil {
		s.internalError(w, "update me", err)
		return
	}
	writeJSON(w, http.StatusOK, toUserJSON(u))
}

// setUserLanguage stores a user's language. When that brings a language
// the server does not keep metadata in yet, every library's details are
// fetched again, now in that language too.
// languageRefreshed remembers when a new language last queued a refresh of
// every library, so a user switching languages back and forth cannot keep
// the server refetching everything: one such refresh per language a day
// (the weekly refresh catches anything missed).
var languageRefreshed = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

func languageRefreshDue(code string) bool {
	languageRefreshed.Lock()
	defer languageRefreshed.Unlock()
	if t, ok := languageRefreshed.at[code]; ok && time.Since(t) < 24*time.Hour {
		return false
	}
	languageRefreshed.at[code] = time.Now()
	return true
}

func (s *server) setUserLanguage(ctx context.Context, u *domain.User, code string) {
	server := s.serverLanguage(ctx)
	before, _ := s.Store.Users().Languages(ctx)
	if err := s.Store.Users().SetLanguage(ctx, u.ID, code); err != nil {
		s.Log.Warn("save language", "user", u.ID, "err", err)
		return
	}
	had := map[string]bool{}
	for _, l := range lang.Wanted(server, before) {
		had[l] = true
	}
	for _, l := range lang.Wanted(server, append(before, code)) {
		if had[l] || !languageRefreshDue(l) {
			continue
		}
		libs, err := s.Store.Libraries().List(ctx)
		if err != nil {
			return
		}
		for _, lib := range libs {
			if _, err := metadata.QueueLibrary(ctx, s.Runner, metadata.LibraryPayload{LibraryID: lib.ID, All: true}); err != nil {
				s.Log.Warn("queue metadata refresh", "library", lib.ID, "err", err)
			}
		}
		return
	}
}

func (s *server) changePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Current string `json:"currentPassword"`
		New     string `json:"newPassword"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p := principal(r)
	// An account made by single sign-on sets its first password after
	// confirming at its provider; it keeps its links then.
	first := !p.User.HasPassword() && req.Current == ""
	if first && !s.ssoConfirmed(r) {
		reauthRequired(w)
		return
	}
	if !first {
		ok, err := auth.VerifyPassword(req.Current, p.User.PasswordHash)
		if err != nil || !ok {
			writeError(w, http.StatusUnprocessableEntity, "wrong_password", "the current password is wrong")
			return
		}
	}
	if err := auth.ValidatePassword(req.New, p.User.Username); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	hash, err := auth.HashPassword(req.New)
	if err != nil {
		s.internalError(w, "hash password", err)
		return
	}
	// Every other device is signed out (this one stays), single sign-on
	// links are removed (a password change is how an account is taken
	// back) and app passwords go.
	var unlinked, revoked int64
	err = s.Store.InTx(r.Context(), func(tx db.Repos) error {
		if err := tx.Users().SetPasswordHash(r.Context(), p.User.ID, hash); err != nil {
			return err
		}
		var err error
		if !first {
			if unlinked, err = tx.OIDC().DeleteUserIdentities(r.Context(), p.User.ID); err != nil {
				return err
			}
		}
		if revoked, err = tx.AppPasswords().DeleteByUser(r.Context(), p.User.ID); err != nil {
			return err
		}
		toks, err := tx.Tokens().ListByUser(r.Context(), p.User.ID)
		if err != nil {
			return err
		}
		for _, t := range toks {
			if t.ID != p.Token.ID && t.RevokedAt == nil {
				if err := tx.Tokens().Revoke(r.Context(), t.ID, db.Now()); err != nil && !errors.Is(err, db.ErrNotFound) {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		s.internalError(w, "change password", err)
		return
	}
	s.Activity.Add(r.Context(), p.User.ID, "info", "auth.password_changed", p.User.Username+" changed their password", nil)
	s.noteUnlinked(r.Context(), p.User, p.User, unlinked, "the password was changed")
	if revoked > 0 {
		s.Activity.Add(r.Context(), p.User.ID, "info", "auth.app_password_revoked",
			fmt.Sprintf("%s's app passwords (%d) revoked with the password change", p.User.Username, revoked), nil)
	}
	w.WriteHeader(http.StatusNoContent)
}

// Prefs are the viewer's playback preferences.
type Prefs struct {
	AudioLanguage    string `json:"audioLanguage"`    // ISO 639 code; "" for the file's default
	SubtitleLanguage string `json:"subtitleLanguage"` // "" for none
	SubtitleMode     string `json:"subtitleMode"`     // off, forced, always
	// SubtitleStyle is the viewer's own look for text subtitles; null
	// follows the server's.
	SubtitleStyle *playback.SubtitleStyle `json:"subtitleStyle"`
	// ServerSubtitleStyle is the server's look (read only).
	ServerSubtitleStyle playback.SubtitleStyle `json:"serverSubtitleStyle"`
	// SegmentSkip is what the player does in each kind of segment (intro,
	// recap, credits, preview): "auto" skips by itself when detection is
	// sure, "ask" shows a button, "off" does nothing.
	SegmentSkip map[string]string `json:"segmentSkip"`
	// WatchOrderList shows the whole watch order on anime pages; null
	// follows the server's default (ServerWatchOrderList, read only).
	WatchOrderList       *bool `json:"watchOrderList"`
	ServerWatchOrderList bool  `json:"serverWatchOrderList"`
	// HideSpoilers: unwatched episodes show only their number and a
	// blurred still. ShowMissingEpisodes: show pages list aired episodes
	// the library lacks. Both are off unless chosen.
	HideSpoilers        bool `json:"hideSpoilers"`
	ShowMissingEpisodes bool `json:"showMissingEpisodes"`
	// StillWatchingAfter is how many episodes play in a row without input
	// before the player asks "Are you still watching?"; 0 never asks.
	StillWatchingAfter int `json:"stillWatchingAfter"`
	// SkipBackSeconds and SkipForwardSeconds are the lengths of the jump
	// buttons and keys (5 to 60).
	SkipBackSeconds    int `json:"skipBackSeconds"`
	SkipForwardSeconds int `json:"skipForwardSeconds"`
	// DefaultQualityHome and DefaultQualityAway are the quality levels playback
	// starts at on the home network and from outside; "" is original. Never
	// above the ceilings.
	DefaultQualityHome string `json:"defaultQualityHome"`
	DefaultQualityAway string `json:"defaultQualityAway"`
	// ReplayGainMode (off, track, album, auto), UntaggedGainDb (-20 to 0)
	// and Gapless are the music player's loudness and gapless settings.
	// MusicSettingsSaved is read only: whether any of them was saved yet
	// (a browser then moves its old local values up once).
	ReplayGainMode     string `json:"replayGainMode"`
	UntaggedGainDb     int    `json:"untaggedGainDb"`
	Gapless            bool   `json:"gapless"`
	MusicSettingsSaved bool   `json:"musicSettingsSaved"`
	// MaxQualityHome and MaxQualityAway are the ceilings an admin set (read
	// only; "" for none), and HomeNetwork whether this connection counts as
	// home (also read only).
	MaxQualityHome string `json:"maxQualityHome"`
	MaxQualityAway string `json:"maxQualityAway"`
	HomeNetwork    bool   `json:"homeNetwork"`
}

func (s *server) prefsOf(r *http.Request, stored string) Prefs {
	var p Prefs
	_ = json.Unmarshal([]byte(stored), &p)
	if p.SubtitleMode == "" {
		p.SubtitleMode = "forced"
	}
	if p.SubtitleStyle != nil && p.SubtitleStyle.Validate() != nil {
		p.SubtitleStyle = nil
	}
	p.SegmentSkip = segmentSkip(p.SegmentSkip)
	pp := playPrefsOf(stored)
	p.StillWatchingAfter, p.SkipBackSeconds, p.SkipForwardSeconds = pp.StillWatchingAfter, pp.SkipBack, pp.SkipFwd
	p.DefaultQualityHome, p.DefaultQualityAway = pp.QualityHome, pp.QualityAway
	p.ReplayGainMode, p.UntaggedGainDb, p.Gapless, p.MusicSettingsSaved = pp.ReplayGain, pp.UntaggedDb, pp.Gapless, pp.MusicSaved
	u := principal(r).User
	p.HomeNetwork = forwarded.Local(r)
	p.MaxQualityHome, p.MaxQualityAway = ceilingFor(u, true), ceilingFor(u, false)
	// A default chosen before an admin lowered the ceiling shows as the ceiling.
	if decision.Exceeds(p.DefaultQualityHome, p.MaxQualityHome) && p.MaxQualityHome != "" {
		p.DefaultQualityHome = p.MaxQualityHome
	}
	if decision.Exceeds(p.DefaultQualityAway, p.MaxQualityAway) && p.MaxQualityAway != "" {
		p.DefaultQualityAway = p.MaxQualityAway
	}
	p.ServerWatchOrderList = s.loadFeatures(r.Context()).WatchOrderList
	p.ServerSubtitleStyle = playback.DefaultSubtitleStyle
	if s.Playback != nil {
		if st, err := s.Playback.LoadSettings(r.Context()); err == nil {
			p.ServerSubtitleStyle = st.Subtitles
		}
	}
	return p
}

func (s *server) getPrefs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.prefsOf(r, principal(r).User.Prefs))
}

func (s *server) putPrefs(w http.ResponseWriter, r *http.Request) {
	var p struct {
		AudioLanguage    string `json:"audioLanguage"`
		SubtitleLanguage string `json:"subtitleLanguage"`
		SubtitleMode     string `json:"subtitleMode"`
		// Left out: kept as it is; null: back to the server's look.
		SubtitleStyle json.RawMessage `json:"subtitleStyle"`
		// Sent back as received; ignored.
		ServerSubtitleStyle json.RawMessage `json:"serverSubtitleStyle"`
		// Left out: kept as it is.
		SegmentSkip map[string]string `json:"segmentSkip"`
		// Left out: kept as it is; null: back to the server's default.
		WatchOrderList json.RawMessage `json:"watchOrderList"`
		// Sent back as received; ignored.
		ServerWatchOrderList json.RawMessage `json:"serverWatchOrderList"`
		// Left out: kept as it is.
		HideSpoilers        *bool `json:"hideSpoilers"`
		ShowMissingEpisodes *bool `json:"showMissingEpisodes"`
		playPrefsIn
		// Sent back as received; ignored.
		MaxQualityHome, MaxQualityAway, HomeNetwork json.RawMessage
		MusicSettingsSaved                          json.RawMessage `json:"musicSettingsSaved"`
	}
	if !decodeJSON(w, r, &p) {
		return
	}
	if len(p.AudioLanguage) > 8 || len(p.SubtitleLanguage) > 8 || !slices.Contains([]string{"off", "forced", "always"}, p.SubtitleMode) {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "languages are short codes; subtitle mode is off, forced or always")
		return
	}
	p.AudioLanguage, p.SubtitleLanguage = strings.ToLower(p.AudioLanguage), strings.ToLower(p.SubtitleLanguage)
	// Keep keys of the prefs object that other clients may have stored.
	all := map[string]any{}
	_ = json.Unmarshal([]byte(principal(r).User.Prefs), &all)
	all["audioLanguage"], all["subtitleLanguage"], all["subtitleMode"] = p.AudioLanguage, p.SubtitleLanguage, p.SubtitleMode
	if p.SegmentSkip != nil {
		if err := validSegmentSkip(p.SegmentSkip); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		// Kinds left out keep their choice.
		merged := map[string]string{}
		if old, ok := all["segmentSkip"].(map[string]any); ok {
			for k, v := range old {
				if str, ok := v.(string); ok {
					merged[k] = str
				}
			}
		}
		for k, v := range p.SegmentSkip {
			merged[k] = v
		}
		all["segmentSkip"] = segmentSkip(merged)
	}
	switch raw := strings.TrimSpace(string(p.SubtitleStyle)); raw {
	case "":
	case "null":
		delete(all, "subtitleStyle")
	default:
		var st playback.SubtitleStyle
		if err := json.Unmarshal(p.SubtitleStyle, &st); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "subtitleStyle is not a subtitle style")
			return
		}
		if err := st.Validate(); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		all["subtitleStyle"] = st
	}
	switch raw := strings.TrimSpace(string(p.WatchOrderList)); raw {
	case "":
	case "null":
		delete(all, "watchOrderList")
	case "true", "false":
		all["watchOrderList"] = raw == "true"
	default:
		writeError(w, http.StatusUnprocessableEntity, "invalid", "watchOrderList is true, false or null")
		return
	}
	if p.HideSpoilers != nil {
		all["hideSpoilers"] = *p.HideSpoilers
	}
	if p.ShowMissingEpisodes != nil {
		all["showMissingEpisodes"] = *p.ShowMissingEpisodes
	}
	if err := p.playPrefsIn.apply(all, principal(r).User); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	raw, _ := json.Marshal(all)
	if len(raw) > 16<<10 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "preferences too large")
		return
	}
	if err := s.Store.Users().SetPrefs(r.Context(), principal(r).User.ID, string(raw)); err != nil {
		s.internalError(w, "save preferences", err)
		return
	}
	writeJSON(w, http.StatusOK, s.prefsOf(r, string(raw)))
}

type historyJSON struct {
	ID            string     `json:"id"`
	ItemID        string     `json:"itemId"`
	ItemTitle     string     `json:"itemTitle"`
	ShowTitle     string     `json:"showTitle,omitempty"`
	StartedAt     time.Time  `json:"startedAt"`
	StoppedAt     *time.Time `json:"stoppedAt,omitempty"`
	EndPositionMs *int64     `json:"endPositionMs,omitempty"`
	Method        string     `json:"method"`
}

func (s *server) myHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := queryLimit(w, r, 50, 500)
	if !ok {
		return
	}
	plays, err := s.Store.Playback().PlaysByUser(r.Context(), principal(r).User.ID, limit)
	if err != nil {
		s.internalError(w, "history", err)
		return
	}
	out := make([]historyJSON, 0, len(plays))
	for _, p := range plays {
		h := historyJSON{ID: p.ID, ItemID: p.ItemID, StartedAt: p.StartedAt, StoppedAt: p.StoppedAt, EndPositionMs: p.EndPositionMs, Method: p.Method}
		if it, err := s.Store.Items().Get(r.Context(), p.ItemID); err == nil {
			h.ItemTitle = it.Title
			if it.ShowID != "" {
				if show, err := s.Store.Items().Get(r.Context(), it.ShowID); err == nil {
					h.ShowTitle = show.Title
				}
			}
		}
		out = append(out, h)
	}
	writeJSON(w, http.StatusOK, out)
}

// ── notifications ────────────────────────────────────────────────────────

func (s *server) myNotifications(w http.ResponseWriter, r *http.Request) {
	limit, ok := queryLimit(w, r, 30, 200)
	if !ok {
		return
	}
	uid := principal(r).User.ID
	list, err := s.Store.Notifications().List(r.Context(), uid, limit)
	if err != nil {
		s.internalError(w, "notifications", err)
		return
	}
	unread, err := s.Store.Notifications().Unread(r.Context(), uid)
	if err != nil {
		s.internalError(w, "notifications", err)
		return
	}
	out := make([]notify.View, len(list))
	for i, n := range list {
		out[i] = notify.ToView(n)
	}
	writeJSON(w, http.StatusOK, map[string]any{"unread": unread, "items": out})
}

func (s *server) readNotifications(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.Notifications().MarkAllRead(r.Context(), principal(r).User.ID, db.Now()); err != nil {
		s.internalError(w, "notifications", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── device-code sign-in ──────────────────────────────────────────────────

func (s *server) deviceCodeStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Device auth.DeviceInfo `json:"device"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	dc, code, err := s.Auth.StartDeviceCode(req.Device, clientIP(r))
	if err != nil {
		w.Header().Set("Retry-After", "120")
		writeError(w, http.StatusTooManyRequests, "rate_limited", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deviceCode": dc, "userCode": auth.FormatUserCode(code), "verificationPath": "/link",
		"expiresIn": int(auth.DeviceCodeTTL.Seconds()), "interval": int(auth.PollInterval.Seconds()),
	})
}

func (s *server) deviceCodePoll(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceCode string `json:"deviceCode"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	raw, p, err := s.Auth.PollDeviceCode(r.Context(), req.DeviceCode, clientIP(r))
	switch {
	case errors.Is(err, auth.ErrAuthorizationPending):
		writeError(w, http.StatusBadRequest, "authorization_pending", err.Error())
	case errors.Is(err, auth.ErrSlowDown):
		writeError(w, http.StatusBadRequest, "slow_down", err.Error())
	case errors.Is(err, auth.ErrDeniedCode):
		writeError(w, http.StatusBadRequest, "access_denied", err.Error())
	case errors.Is(err, auth.ErrExpiredCode), errors.Is(err, auth.ErrUnknownCode):
		writeError(w, http.StatusBadRequest, "expired_token", err.Error())
	case errors.Is(err, auth.ErrAccountDisabled):
		writeError(w, http.StatusForbidden, "account_disabled", err.Error())
	case err != nil:
		s.internalError(w, "device code", err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"token": raw, "user": toUserJSON(p.User), "deviceId": p.Token.DeviceID})
	}
}

func (s *server) deviceCodeDecide(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserCode string `json:"userCode"`
		Approve  *bool  `json:"approve"` // absent: only look the code up
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p := principal(r)
	var dev auth.DeviceInfo
	var err error
	if req.Approve == nil {
		dev, err = s.Auth.LookupDeviceCode(p.User.ID, req.UserCode)
	} else {
		dev, err = s.Auth.DecideDeviceCode(r.Context(), p, req.UserCode, *req.Approve)
	}
	switch {
	case errors.Is(err, auth.ErrTooManyAttempts):
		writeError(w, http.StatusTooManyRequests, "rate_limited", err.Error())
	case errors.Is(err, auth.ErrUnknownCode):
		writeError(w, http.StatusNotFound, "unknown_code", err.Error())
	case err != nil:
		s.internalError(w, "device code", err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"device": map[string]string{
			"name": dev.Name, "client": dev.Client, "platform": dev.Platform}})
	}
}

// ── admin: statistics ────────────────────────────────────────────────────

func (s *server) stats(w http.ResponseWriter, r *http.Request) {
	days := 30
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 365 {
			writeError(w, http.StatusBadRequest, "bad_request", "days must be 1 to 365")
			return
		}
		days = n
	}
	since := db.Now().Add(-time.Duration(days) * 24 * time.Hour)
	plays, err := s.Store.Playback().PlaysSince(r.Context(), since)
	if err != nil {
		s.internalError(w, "stats", err)
		return
	}
	type count struct {
		ID    string  `json:"id"`
		Name  string  `json:"name"`
		Plays int     `json:"plays"`
		Hours float64 `json:"hours"`
	}
	byDay := map[string]int{}
	methods := map[string]int{}
	reasons := map[string]int{}
	users := map[string]*count{}
	titles := map[string]*count{}
	var hours float64
	for _, p := range plays {
		byDay[p.StartedAt.Format("2006-01-02")]++
		methods[p.Method]++
		var rs []string
		_ = json.Unmarshal([]byte(p.TranscodeReasons), &rs)
		for _, x := range rs {
			reasons[x]++
		}
		watched := 0.0
		if p.EndPositionMs != nil && *p.EndPositionMs > p.StartPositionMs {
			watched = float64(*p.EndPositionMs-p.StartPositionMs) / 3_600_000
		}
		hours += watched
		u := users[p.UserID]
		if u == nil {
			u = &count{ID: p.UserID}
			if usr, err := s.Store.Users().Get(r.Context(), p.UserID); err == nil {
				u.Name = usr.Username
			}
			users[p.UserID] = u
		}
		u.Plays++
		u.Hours += watched
		// Episodes count towards their show.
		key, name := p.ItemID, ""
		if it, err := s.Store.Items().Get(r.Context(), p.ItemID); err == nil {
			name = it.Title
			if it.ShowID != "" {
				if show, err := s.Store.Items().Get(r.Context(), it.ShowID); err == nil {
					key, name = show.ID, show.Title
				}
			}
		}
		t := titles[key]
		if t == nil {
			t = &count{ID: key, Name: name}
			titles[key] = t
		}
		t.Plays++
		t.Hours += watched
	}
	sorted := func(m map[string]*count, n int) []count {
		out := make([]count, 0, len(m))
		for _, c := range m {
			c.Hours = float64(int(c.Hours*10+0.5)) / 10
			out = append(out, *c)
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Plays != out[j].Plays {
				return out[i].Plays > out[j].Plays
			}
			return out[i].Name < out[j].Name
		})
		if len(out) > n {
			out = out[:n]
		}
		return out
	}
	type day struct {
		Date  string `json:"date"`
		Plays int    `json:"plays"`
	}
	series := []day{}
	for d := 0; d < days; d++ {
		date := since.Add(time.Duration(d+1) * 24 * time.Hour).Format("2006-01-02")
		series = append(series, day{date, byDay[date]})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"days": days, "plays": len(plays), "hours": float64(int(hours*10+0.5)) / 10,
		"methods": methods, "reasons": reasons, "byDay": series,
		"topTitles": sorted(titles, 10), "users": sorted(users, 50),
	})
}
