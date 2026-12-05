package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"muncher/internal/auth"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/forwarded"
	"muncher/internal/lang"
	"muncher/internal/ratings"
)

// Invite links: an admin makes a link that lets someone make their own
// account, with the role, libraries, age limit and rights chosen in advance.
//
// The code is 144 random bits, shown once; only its hash is stored. Using an
// invite counts the use and creates the account in one transaction, so an
// invite is never used more often than allowed. What an invite grants is
// checked against its maker's role when it is made and again when it is
// used: invites from an admin who was demoted, disabled or deleted stop
// working. Links carry the code after '#', and the public routes take it in
// the body (never the path), so it stays out of request logs; they answer
// every unusable code alike, and are rate-limited per address.

const (
	inviteMaxUses     = 100
	inviteMaxHours    = 90 * 24
	inviteDefaultDays = 7
	inviteNoteMax     = 200
)

// inviteUnusable is the one answer for a code that is unknown, expired,
// used up or withdrawn, or whose maker may no longer grant it.
func inviteUnusable(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "invite_invalid",
		"this invite link does not work: it may have expired, been used up or been withdrawn")
}

// mayGrant reports whether u may make (or still stand behind) an invite for
// role: the owner may invite anyone, admins anyone but admins.
func mayGrant(u *domain.User, role domain.Role) bool {
	if u == nil || u.Disabled {
		return false
	}
	return u.Role == domain.RoleOwner || (u.Role == domain.RoleAdmin && role != domain.RoleAdmin)
}

func inviteState(i *domain.Invite, now time.Time) string {
	switch {
	case i.RevokedAt != nil:
		return "revoked"
	case i.Uses >= i.MaxUses:
		return "used"
	case !now.Before(i.ExpiresAt):
		return "expired"
	}
	return "active"
}

type inviteUserJSON struct {
	ID       string     `json:"id"`
	Username string     `json:"username"`
	At       *time.Time `json:"at,omitempty"`
}

type inviteJSON struct {
	ID               string           `json:"id"`
	Note             string           `json:"note"`
	Role             string           `json:"role"`
	AllLibraries     bool             `json:"allLibraries"`
	LibraryIDs       []string         `json:"libraryIds"`
	MaxAge           *int             `json:"maxAge"`
	BlockUnrated     bool             `json:"blockUnrated"`
	CanDownload      *bool            `json:"canDownload"`
	CanRequest       *bool            `json:"canRequest"`
	RequireTwoFactor bool             `json:"requireTwoFactor"`
	MaxUses          int              `json:"maxUses"`
	Uses             int              `json:"uses"`
	CreatedAt        time.Time        `json:"createdAt"`
	ExpiresAt        time.Time        `json:"expiresAt"`
	RevokedAt        *time.Time       `json:"revokedAt,omitempty"`
	State            string           `json:"state"`
	CreatedBy        *inviteUserJSON  `json:"createdBy,omitempty"`
	Joined           []inviteUserJSON `json:"joined"`
}

func toInviteJSON(i *domain.Invite, names map[string]string, joined []inviteUserJSON, now time.Time) inviteJSON {
	j := inviteJSON{ID: i.ID, Note: i.Note, Role: string(i.Role), AllLibraries: i.AllLibraries, LibraryIDs: i.LibraryIDs,
		MaxAge: i.MaxAge, BlockUnrated: i.BlockUnrated, CanDownload: i.CanDownload, CanRequest: i.CanRequest,
		RequireTwoFactor: i.RequireTwoFactor, MaxUses: i.MaxUses, Uses: i.Uses, CreatedAt: i.CreatedAt,
		ExpiresAt: i.ExpiresAt, RevokedAt: i.RevokedAt, State: inviteState(i, now), Joined: joined}
	if j.LibraryIDs == nil {
		j.LibraryIDs = []string{}
	}
	if j.Joined == nil {
		j.Joined = []inviteUserJSON{}
	}
	if i.CreatedBy != "" {
		j.CreatedBy = &inviteUserJSON{ID: i.CreatedBy, Username: names[i.CreatedBy]}
	}
	return j
}

func (s *server) listInvites(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := s.Store.Invites().List(ctx)
	if err != nil {
		s.internalError(w, "list invites", err)
		return
	}
	uses, err := s.Store.Invites().Uses(ctx)
	if err != nil {
		s.internalError(w, "invite uses", err)
		return
	}
	users, err := s.Store.Users().List(ctx)
	if err != nil {
		s.internalError(w, "list users", err)
		return
	}
	names := map[string]string{}
	for _, u := range users {
		names[u.ID] = u.Username
	}
	joined := map[string][]inviteUserJSON{}
	for _, u := range uses {
		at := u.At
		joined[u.InviteID] = append(joined[u.InviteID], inviteUserJSON{ID: u.UserID, Username: u.Username, At: &at})
	}
	now := db.Now()
	out := make([]inviteJSON, len(list))
	for n, i := range list {
		out[n] = toInviteJSON(i, names, joined[i.ID], now)
	}
	writeJSON(w, http.StatusOK, map[string]any{"invites": out, "ageLimits": ratings.Limits})
}

func (s *server) createInvite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Role             string   `json:"role"` // user (the default), child or admin
		AllLibraries     *bool    `json:"allLibraries"`
		LibraryIDs       []string `json:"libraryIds"`
		MaxAge           *int     `json:"maxAge"`
		BlockUnrated     bool     `json:"blockUnrated"`
		CanDownload      *bool    `json:"canDownload"`
		CanRequest       *bool    `json:"canRequest"`
		RequireTwoFactor bool     `json:"requireTwoFactor"`
		ExpiresInHours   *int     `json:"expiresInHours"`
		MaxUses          *int     `json:"maxUses"`
		Note             string   `json:"note"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	me := principal(r).User
	now := db.Now()
	inv := &domain.Invite{ID: db.NewID(), CreatedBy: me.ID, CreatedAt: now, MaxUses: 1,
		ExpiresAt: now.Add(inviteDefaultDays * 24 * time.Hour), AllLibraries: true, LibraryIDs: []string{},
		MaxAge: req.MaxAge, BlockUnrated: req.BlockUnrated, CanDownload: req.CanDownload, CanRequest: req.CanRequest,
		RequireTwoFactor: req.RequireTwoFactor, Note: strings.TrimSpace(req.Note)}

	switch inv.Role = domain.Role(req.Role); inv.Role {
	case "":
		inv.Role = domain.RoleUser
	case domain.RoleUser, domain.RoleChild, domain.RoleAdmin:
	default:
		writeError(w, http.StatusUnprocessableEntity, "invalid", "role must be user, child or admin")
		return
	}
	if !mayGrant(me, inv.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "only the owner can invite admins")
		return
	}
	if req.MaxUses != nil {
		if *req.MaxUses < 1 || *req.MaxUses > inviteMaxUses {
			writeError(w, http.StatusUnprocessableEntity, "invalid", fmt.Sprintf("an invite can be used 1 to %d times", inviteMaxUses))
			return
		}
		inv.MaxUses = *req.MaxUses
	}
	if req.ExpiresInHours != nil {
		if *req.ExpiresInHours < 1 || *req.ExpiresInHours > inviteMaxHours {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "an invite lasts 1 hour to 90 days")
			return
		}
		inv.ExpiresAt = now.Add(time.Duration(*req.ExpiresInHours) * time.Hour)
	}
	if utf8.RuneCountInString(inv.Note) > inviteNoteMax {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "the note is too long")
		return
	}
	if inv.MaxAge != nil && (*inv.MaxAge < 0 || *inv.MaxAge > 21) {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "the age limit must be 0 to 21, or null for none")
		return
	}
	if inv.RequireTwoFactor && s.Auth.Secrets == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", auth.ErrNoSecretBox.Error())
		return
	}
	if req.AllLibraries != nil {
		inv.AllLibraries = *req.AllLibraries
	}
	if !inv.AllLibraries {
		all, err := s.Store.Libraries().List(ctx)
		if err != nil {
			s.internalError(w, "libraries", err)
			return
		}
		for _, id := range req.LibraryIDs {
			if !slices.ContainsFunc(all, func(l *domain.Library) bool { return l.ID == id }) {
				writeError(w, http.StatusUnprocessableEntity, "invalid", "unknown library "+id)
				return
			}
			if !slices.Contains(inv.LibraryIDs, id) {
				inv.LibraryIDs = append(inv.LibraryIDs, id)
			}
		}
	}
	// Admins see everything and may do everything; limits would mean nothing.
	if inv.Role.IsAdmin() {
		inv.AllLibraries, inv.LibraryIDs, inv.MaxAge, inv.BlockUnrated = true, []string{}, nil, false
		inv.CanDownload, inv.CanRequest = nil, nil
	}
	if inv.MaxAge == nil {
		inv.BlockUnrated = false
	}

	code, hash := auth.NewInviteCode()
	inv.CodeHash = hash
	err := s.Store.InTx(ctx, func(tx db.Repos) error {
		// The maker must still hold the role this request was authorized
		// with (and keeps it until the invite is stored).
		if ok, err := tx.Invites().HoldMaker(ctx, me.ID, inv.Role); err != nil {
			return err
		} else if !ok {
			return db.ErrConflict
		}
		return tx.Invites().Insert(ctx, inv)
	})
	if errors.Is(err, db.ErrConflict) {
		writeError(w, http.StatusConflict, "conflict", "your account was changed meanwhile; reload and try again")
		return
	}
	if err != nil {
		s.internalError(w, "create invite", err)
		return
	}
	s.Activity.Add(ctx, me.ID, "info", "invite.created",
		fmt.Sprintf("%s made an invite link for %s (%s)", me.Username, inviteRoleName(inv.Role), usesText(inv.MaxUses)),
		map[string]any{"invite": inv.ID})
	// The code goes after '#': browsers do not send it, so it stays out of
	// proxies' logs and Referer headers.
	path := "/invite#" + code
	// Built on the server's public address when an admin set one; else on
	// the address this request came to.
	base := s.publicURL(ctx)
	if base == "" {
		base = forwarded.Scheme(r) + "://" + r.Host
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"invite": toInviteJSON(inv, map[string]string{me.ID: me.Username}, nil, now),
		// Shown this once: only the hash is kept.
		"code": code, "path": path,
		"url": base + path,
	})
}

func inviteRoleName(r domain.Role) string {
	switch r {
	case domain.RoleAdmin:
		return "an admin"
	case domain.RoleChild:
		return "a child"
	}
	return "an adult"
}

func usesText(n int) string {
	if n == 1 {
		return "one use"
	}
	return fmt.Sprintf("%d uses", n)
}

// revokeInvite withdraws an invite. Admins may withdraw any invite they could
// have made; invites for admins only the owner.
func (s *server) revokeInvite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	me := principal(r).User
	inv, err := s.Store.Invites().Get(ctx, r.PathValue("id"))
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no such invite")
		return
	}
	if err != nil {
		s.internalError(w, "get invite", err)
		return
	}
	if !mayGrant(me, inv.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "only the owner can withdraw invites for admins")
		return
	}
	err = s.Store.Invites().Revoke(ctx, inv.ID, db.Now())
	if errors.Is(err, db.ErrNotFound) {
		w.WriteHeader(http.StatusNoContent) // withdrawn already
		return
	}
	if err != nil {
		s.internalError(w, "revoke invite", err)
		return
	}
	s.Activity.Add(ctx, me.ID, "info", "invite.revoked", me.Username+" withdrew an invite link", map[string]any{"invite": inv.ID})
	w.WriteHeader(http.StatusNoContent)
}

// ── the public invite page ───────────────────────────────────────────────

// usableInvite finds the invite for a code if it can make an account now:
// usable, and its maker may still grant it. ok is false after answering.
func (s *server) usableInvite(w http.ResponseWriter, r *http.Request, code, ip string) (*domain.Invite, bool) {
	ctx := r.Context()
	if !auth.LooksLikeInviteCode(code) {
		s.inviteLimit.Fail(ip, "")
		inviteUnusable(w)
		return nil, false
	}
	inv, err := s.Store.Invites().GetByHash(ctx, auth.HashInviteCode(code))
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		s.internalError(w, "find invite", err)
		return nil, false
	}
	if err != nil || !inv.Usable(db.Now()) {
		s.inviteLimit.Fail(ip, "")
		inviteUnusable(w)
		return nil, false
	}
	maker, err := s.Store.Users().Get(ctx, inv.CreatedBy)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		s.internalError(w, "invite maker", err)
		return nil, false
	}
	if !mayGrant(maker, inv.Role) {
		// Not the guest's doing: no lockout, but the same answer.
		s.inviteRefused(ctx, inv)
		inviteUnusable(w)
		return nil, false
	}
	return inv, true
}

// refusedNoted remembers when a refused invite was last noted, so someone
// reloading its page cannot fill the activity log: once an hour per invite.
var refusedNoted = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

// inviteRefused notes an invite that stopped working because its maker may
// no longer grant it.
func (s *server) inviteRefused(ctx context.Context, inv *domain.Invite) {
	refusedNoted.Lock()
	last, seen := refusedNoted.at[inv.ID]
	if seen && time.Since(last) < time.Hour {
		refusedNoted.Unlock()
		return
	}
	if len(refusedNoted.at) > 10000 {
		clear(refusedNoted.at)
	}
	refusedNoted.at[inv.ID] = time.Now()
	refusedNoted.Unlock()
	s.Activity.Add(ctx, inv.CreatedBy, "warn", "invite.refused",
		"An invite link was refused: the admin who made it may no longer grant it", map[string]any{"invite": inv.ID})
}

// ForgetRefusedInvites drops what inviteRefused no longer needs (notes over
// an hour old); the invites clean-up task calls it.
func ForgetRefusedInvites() {
	refusedNoted.Lock()
	defer refusedNoted.Unlock()
	for id, at := range refusedNoted.at {
		if time.Since(at) >= time.Hour {
			delete(refusedNoted.at, id)
		}
	}
}

// inviteGate reserves an attempt with the invite limiter; ok is false after
// answering.
func (s *server) inviteGate(w http.ResponseWriter, ip string) (release func(), ok bool) {
	ok, wait, release := s.inviteLimit.Begin(ip, "")
	if !ok {
		w.Header().Set("Retry-After", retryAfter(wait))
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many attempts; try again later")
		return release, false
	}
	return release, true
}

// lookupInvite tells the invite page whether a code works, and whether the
// account will need two-factor sign-in; nothing else about the invite.
func (s *server) lookupInvite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ip := clientIP(r)
	release, ok := s.inviteGate(w, ip)
	defer release()
	if !ok {
		return
	}
	inv, ok := s.usableInvite(w, r, strings.TrimSpace(req.Code), ip)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"usable": true, "requireTwoFactor": inv.RequireTwoFactor})
}

var (
	errInviteGone = errors.New("invite no longer usable")
	errNameTaken  = errors.New("user name taken")
)

// acceptInvite makes the guest's account and signs them in.
//
// User names: a guest has to learn that a name is taken to choose another,
// so that answer differs from the others. It is given only to someone
// holding a working code (checked first), after the password was hashed
// (taken and free names take the same time), and each one counts against
// the address's limit, so names cannot be listed through it.
func (s *server) acceptInvite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code      string          `json:"code"`
		Username  string          `json:"username"`
		Password  string          `json:"password"`
		Language  string          `json:"language"`
		Device    auth.DeviceInfo `json:"device"`
		UseCookie bool            `json:"useCookie"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	ip := clientIP(r)
	release, ok := s.inviteGate(w, ip)
	defer release()
	if !ok {
		return
	}
	code := strings.TrimSpace(req.Code)
	if !auth.LooksLikeInviteCode(code) {
		s.inviteLimit.Fail(ip, "")
		inviteUnusable(w)
		return
	}
	name := strings.TrimSpace(req.Username)
	if err := domain.ValidateUsername(name); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	if err := auth.ValidatePassword(req.Password, name); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	language := ""
	if req.Language != "" {
		if language = lang.Of(req.Language); !lang.Valid(language) {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "choose one of the languages Muncher speaks")
			return
		}
	}
	if _, ok := s.usableInvite(w, r, code, ip); !ok {
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.internalError(w, "hash password", err)
		return
	}

	now := db.Now()
	u := &domain.User{ID: db.NewID(), Username: name, DisplayName: name, PasswordHash: hash, CreatedAt: now}
	var inv *domain.Invite
	var entry *domain.Activity
	err = s.Store.InTx(ctx, func(tx db.Repos) error {
		// First the use: on PostgreSQL its row lock makes a concurrent use of
		// the same invite wait here until this transaction ends.
		var err error
		if inv, err = tx.Invites().Use(ctx, auth.HashInviteCode(code), now); errors.Is(err, db.ErrNotFound) {
			return errInviteGone
		} else if err != nil {
			return err
		}
		if ok, err := tx.Invites().HoldMaker(ctx, inv.CreatedBy, inv.Role); err != nil {
			return err
		} else if !ok {
			return errInviteGone
		}
		u.Role, u.AllLibraries, u.MaxAge, u.BlockUnrated = inv.Role, inv.AllLibraries, inv.MaxAge, inv.BlockUnrated
		if u.Role.IsAdmin() {
			u.AllLibraries, u.MaxAge, u.BlockUnrated = true, nil, false
		}
		if u.MaxAge != nil {
			for _, l := range ratings.Limits {
				if l.Age == *u.MaxAge {
					u.MaxContentRating = l.Label
				}
			}
		}
		if err := tx.Users().Create(ctx, u); errors.Is(err, db.ErrConflict) {
			return errNameTaken
		} else if err != nil {
			return err
		}
		if !u.AllLibraries {
			if err := tx.Users().SetLibraries(ctx, u.ID, inv.LibraryIDs); err != nil {
				return err
			}
		}
		if inv.CanRequest != nil && !u.Role.IsAdmin() {
			if err := tx.Requests().SetRules(ctx, &domain.RequestRules{UserID: u.ID, CanRequest: inv.CanRequest, UpdatedAt: now}); err != nil {
				return err
			}
		}
		rights := &domain.UserRights{UserID: u.ID, RequireTwoFactor: inv.RequireTwoFactor, UpdatedAt: now}
		if !u.Role.IsAdmin() {
			rights.CanDownload = inv.CanDownload
		}
		if err := tx.Users().SetRights(ctx, rights); err != nil {
			return err
		}
		if err := tx.Invites().AddUse(ctx, domain.InviteUse{InviteID: inv.ID, UserID: u.ID, At: now}); err != nil {
			return err
		}
		maker := "a deleted account"
		if m, err := tx.Users().Get(ctx, inv.CreatedBy); err == nil {
			maker = m.Username
		}
		data, _ := json.Marshal(map[string]string{"invite": inv.ID, "user": u.ID, "ip": ip})
		entry = &domain.Activity{ID: db.NewID(), At: now, UserID: u.ID, Severity: "info", Kind: "invite.used",
			Message: fmt.Sprintf("%s joined with an invite link from %s", u.Username, maker), Data: string(data)}
		return tx.Activity().Add(ctx, entry)
	})
	switch {
	case errors.Is(err, errInviteGone):
		// Used up or withdrawn meanwhile, or its maker lost the right.
		s.inviteLimit.Fail(ip, "")
		inviteUnusable(w)
		return
	case errors.Is(err, errNameTaken):
		s.inviteLimit.Fail(ip, "")
		writeError(w, http.StatusConflict, "username_taken", "that user name is taken; choose another")
		return
	case err != nil:
		s.internalError(w, "accept invite", err)
		return
	}
	s.Activity.Published(entry)
	if language != "" {
		s.setUserLanguage(ctx, u, language)
		u.Language = language
	}

	raw, p, err := s.Auth.Issue(ctx, u, req.Device, ip, "signed up with an invite link")
	if err != nil {
		s.internalError(w, "sign in after invite", err)
		return
	}
	resp := map[string]any{"user": toUserJSON(p.User), "deviceId": p.Token.DeviceID}
	if req.UseCookie {
		setSessionCookie(w, r, raw)
	} else {
		resp["token"] = raw
	}
	writeJSON(w, http.StatusCreated, resp)
}

// ── per-person rights ────────────────────────────────────────────────────

type rightsJSON struct {
	// CanDownload: true or false decides for this person; null follows the
	// server's rule for their role.
	CanDownload      *bool `json:"canDownload"`
	RequireTwoFactor bool  `json:"requireTwoFactor"`
}

func (s *server) userRights(w http.ResponseWriter, r *http.Request) {
	u, ok := s.managedUser(w, r)
	if !ok {
		return
	}
	rt, err := s.Store.Users().Rights(r.Context(), u.ID)
	switch {
	case errors.Is(err, db.ErrNotFound):
		rt = &domain.UserRights{}
	case err != nil:
		s.internalError(w, "user rights", err)
		return
	}
	writeJSON(w, http.StatusOK, rightsJSON{CanDownload: rt.CanDownload, RequireTwoFactor: rt.RequireTwoFactor})
}

func (s *server) putUserRights(w http.ResponseWriter, r *http.Request) {
	var req rightsJSON
	if !decodeJSON(w, r, &req) {
		return
	}
	u, ok := s.managedUser(w, r)
	if !ok {
		return
	}
	if req.RequireTwoFactor && s.Auth.Secrets == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", auth.ErrNoSecretBox.Error())
		return
	}
	if u.Role.IsAdmin() {
		req.CanDownload = nil // admins may always download
	}
	me := principal(r).User
	// The caller must still be allowed to manage this account when the
	// change is written: an admin for others' accounts, the owner for
	// admins' (as managedUser decided), and the account's role unchanged.
	need := u.Role
	switch {
	case u.ID == me.ID:
		need = domain.RoleUser
	case need == domain.RoleOwner:
		need = domain.RoleAdmin
	}
	err := s.Store.InTx(r.Context(), func(tx db.Repos) error {
		if ok, err := tx.Invites().HoldMaker(r.Context(), me.ID, need); err != nil {
			return err
		} else if !ok {
			return db.ErrConflict
		}
		if now, err := tx.Users().Get(r.Context(), u.ID); err != nil && !errors.Is(err, db.ErrNotFound) {
			return err
		} else if err != nil || now.Role != u.Role {
			return db.ErrConflict
		}
		return tx.Users().SetRights(r.Context(), &domain.UserRights{UserID: u.ID, CanDownload: req.CanDownload,
			RequireTwoFactor: req.RequireTwoFactor})
	})
	if errors.Is(err, db.ErrConflict) {
		writeError(w, http.StatusConflict, "conflict", "the account was changed meanwhile; reload and try again")
		return
	}
	if err != nil {
		s.internalError(w, "save user rights", err)
		return
	}
	s.Activity.Add(r.Context(), me.ID, "info", "user.updated", me.Username+" changed the rights of "+u.Username, map[string]any{"user": u.ID})
	writeJSON(w, http.StatusOK, req)
}

// ── two-factor sign-in demanded of one person ───────────────────────────

// mustSetUpTwoFactor reports whether u must turn on two-factor sign-in
// before anything else (an admin, or their invite, asked for it). Without
// the server's secret key it cannot be set up, so it is not demanded then.
func (s *server) mustSetUpTwoFactor(ctx context.Context, u *domain.User) (bool, error) {
	if s.Auth == nil || s.Auth.Secrets == nil {
		return false, nil
	}
	rt, err := s.Store.Users().Rights(ctx, u.ID)
	if errors.Is(err, db.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return rt.RequireTwoFactor && !s.Auth.HasTOTP(ctx, u.ID), nil
}

// twoFactorSetupRoutes are what someone who must first turn on two-factor
// sign-in may use meanwhile. An account single sign-on made has no password:
// it confirms the setup at its provider (GET /me/oidc shows how).
var twoFactorSetupRoutes = map[string]bool{
	"GET /api/v1/auth/me": true, "POST /api/v1/auth/logout": true, "PATCH /api/v1/me": true,
	"GET /api/v1/me/2fa": true, "POST /api/v1/me/2fa/setup": true, "POST /api/v1/me/2fa/enable": true,
	"GET /api/v1/me/oidc": true, "POST /api/v1/me/oidc/confirm": true,
}
