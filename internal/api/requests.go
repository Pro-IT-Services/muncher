package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/metadata"
	"muncher/internal/requests"
)

// requestError turns a requests error into an answer.
func (s *server) requestError(w http.ResponseWriter, what string, err error) {
	var qe *requests.QuotaError
	var re *requests.RequestedError
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such request, issue or target")
	case errors.As(err, &qe):
		writeError(w, http.StatusTooManyRequests, "quota", qe.Error())
	case errors.As(err, &re):
		writeError(w, http.StatusConflict, "already_requested", re.Error())
	case errors.Is(err, requests.ErrDisabled):
		writeError(w, http.StatusForbidden, "requests_disabled", err.Error())
	case errors.Is(err, requests.ErrNotAllowed), errors.Is(err, requests.ErrNo4K), errors.Is(err, requests.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, requests.ErrNoTMDb):
		writeError(w, http.StatusConflict, "no_tmdb_key", err.Error())
	case errors.Is(err, requests.ErrAvailable):
		writeError(w, http.StatusConflict, "available", err.Error())
	case errors.Is(err, requests.ErrNoSeasons):
		writeError(w, http.StatusConflict, "nothing_to_request", err.Error())
	case errors.Is(err, requests.ErrState):
		writeError(w, http.StatusConflict, "wrong_state", err.Error())
	case errors.Is(err, requests.ErrBadInput):
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, metadata.ErrUnknownList):
		writeError(w, http.StatusNotFound, "not_found", "no such list")
	case errors.Is(err, metadata.ErrTMDbAuth):
		writeError(w, http.StatusBadGateway, "upstream", "TMDb rejected the server's key")
	case requests.TargetError(err):
		writeError(w, http.StatusBadGateway, "target", err.Error())
	case strings.HasPrefix(err.Error(), "tmdb "):
		s.Log.Warn(what, "err", err)
		writeError(w, http.StatusBadGateway, "upstream", "TMDb could not be reached; try again")
	default:
		s.internalError(w, what, err)
	}
}

func queryInt(r *http.Request, name string, def, lo, hi int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil || n < lo || n > hi {
		return def
	}
	return n
}

// mayDiscover checks that the user may browse and request.
func (s *server) mayDiscover(w http.ResponseWriter, r *http.Request) bool {
	lim, err := s.Requests.Limits(r.Context(), principal(r).User)
	if err != nil {
		s.internalError(w, "request limits", err)
		return false
	}
	switch {
	case !lim.Enabled:
		s.requestError(w, "", requests.ErrDisabled)
		return false
	case !lim.CanRequest:
		s.requestError(w, "", requests.ErrNotAllowed)
		return false
	}
	return true
}

func (s *server) discover(w http.ResponseWriter, r *http.Request) {
	if !s.mayDiscover(w, r) {
		return
	}
	page, err := s.Requests.Discover(r.Context(), principal(r).User, r.PathValue("list"), r.URL.Query().Get("q"),
		queryInt(r, "page", 1, 1, 500))
	if err != nil {
		s.requestError(w, "discover", err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *server) discoverTitle(w http.ResponseWriter, r *http.Request) {
	if !s.mayDiscover(w, r) {
		return
	}
	kind := r.PathValue("type")
	id, err := strconv.Atoi(r.PathValue("id"))
	if (kind != domain.MediaMovie && kind != domain.MediaShow) || err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "not_found", "no such title")
		return
	}
	t, err := s.Requests.Title(r.Context(), principal(r).User, kind, id)
	if err != nil {
		s.requestError(w, "discover title", err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *server) myRequestLimits(w http.ResponseWriter, r *http.Request) {
	lim, err := s.Requests.Limits(r.Context(), principal(r).User)
	if err != nil {
		s.internalError(w, "request limits", err)
		return
	}
	writeJSON(w, http.StatusOK, lim)
}

func (s *server) listRequests(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := domain.RequestFilter{Status: q.Get("status"), MediaType: q.Get("type"),
		Limit: queryInt(r, "limit", 50, 1, 200), Offset: queryInt(r, "offset", 0, 0, 1_000_000)}
	switch f.Status {
	case "", "open", domain.RequestPending, domain.RequestApproved, domain.RequestDeclined, domain.RequestProcessing,
		domain.RequestPartial, domain.RequestAvailable, domain.RequestFailed:
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "unknown status")
		return
	}
	if f.MediaType != "" && f.MediaType != domain.MediaMovie && f.MediaType != domain.MediaShow {
		writeError(w, http.StatusBadRequest, "bad_request", "type must be movie or show")
		return
	}
	p := principal(r)
	if q.Get("mine") == "1" {
		f.UserID = p.User.ID
	}
	list, total, err := s.Requests.List(r.Context(), p.User, f)
	if err != nil {
		s.requestError(w, "list requests", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": total, "results": list})
}

func (s *server) createRequest(w http.ResponseWriter, r *http.Request) {
	var in requests.CreateInput
	if !decodeJSON(w, r, &in) {
		return
	}
	p := principal(r)
	req, err := s.Requests.Create(r.Context(), p.User, in)
	if err != nil {
		s.requestError(w, "create request", err)
		return
	}
	v, err := s.Requests.View(r.Context(), req, p.User)
	if err != nil {
		s.internalError(w, "request view", err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *server) getRequest(w http.ResponseWriter, r *http.Request) {
	v, err := s.Requests.Get(r.Context(), principal(r).User, r.PathValue("id"))
	if err != nil {
		s.requestError(w, "get request", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *server) deleteRequest(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if err := s.Requests.Delete(r.Context(), p.User, r.PathValue("id")); err != nil {
		if errors.Is(err, requests.ErrForbidden) {
			err = db.ErrNotFound // others' requests are not there for you
		}
		s.requestError(w, "delete request", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decideRequest runs an admin decision and answers with the request.
func (s *server) decideRequest(w http.ResponseWriter, r *http.Request, what string, fn func(admin *domain.User) (*domain.Request, error)) {
	p := principal(r)
	req, err := fn(p.User)
	if err != nil {
		s.requestError(w, what, err)
		return
	}
	s.Activity.Add(r.Context(), p.User.ID, "info", "request."+what, "Request for "+req.Title+": "+what+" by "+p.User.Username, nil)
	v, err := s.Requests.View(r.Context(), req, p.User)
	if err != nil {
		s.internalError(w, "request view", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *server) approveRequest(w http.ResponseWriter, r *http.Request) {
	var in requests.ApproveInput
	if !decodeJSON(w, r, &in) {
		return
	}
	s.decideRequest(w, r, "approved", func(admin *domain.User) (*domain.Request, error) {
		return s.Requests.Approve(r.Context(), admin, r.PathValue("id"), in)
	})
}

func (s *server) declineRequest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reason string `json:"reason"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	s.decideRequest(w, r, "declined", func(admin *domain.User) (*domain.Request, error) {
		return s.Requests.Decline(r.Context(), admin, r.PathValue("id"), in.Reason)
	})
}

func (s *server) retryRequest(w http.ResponseWriter, r *http.Request) {
	var in requests.ApproveInput
	if !decodeJSON(w, r, &in) {
		return
	}
	s.decideRequest(w, r, "sent again", func(*domain.User) (*domain.Request, error) {
		return s.Requests.Retry(r.Context(), r.PathValue("id"), in)
	})
}

func (s *server) markRequestAvailable(w http.ResponseWriter, r *http.Request) {
	s.decideRequest(w, r, "marked available", func(*domain.User) (*domain.Request, error) {
		return s.Requests.MarkAvailable(r.Context(), r.PathValue("id"))
	})
}

// ── admin: settings and targets ──────────────────────────────────────────

func (s *server) requestSettingsJSON(w http.ResponseWriter, r *http.Request) {
	st, err := s.Requests.LoadSettings(r.Context())
	if err != nil {
		s.internalError(w, "request settings", err)
		return
	}
	tok, err := s.Requests.HookToken(r.Context(), false)
	if err != nil {
		s.internalError(w, "hook token", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": st, "hook": map[string]string{
		"path": "/api/v1/hooks/arr", "username": "muncher", "password": tok}})
}

func (s *server) getRequestSettings(w http.ResponseWriter, r *http.Request) {
	s.requestSettingsJSON(w, r)
}

func (s *server) putRequestSettings(w http.ResponseWriter, r *http.Request) {
	var st requests.Settings
	if !decodeJSON(w, r, &st) {
		return
	}
	if err := s.Requests.SaveSettings(r.Context(), st); err != nil {
		if strings.Contains(err.Error(), "must") {
			writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		s.internalError(w, "save request settings", err)
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "settings.requests", "Request settings changed by "+p.User.Username, nil)
	s.requestSettingsJSON(w, r)
}

func (s *server) rotateHookToken(w http.ResponseWriter, r *http.Request) {
	if _, err := s.Requests.HookToken(r.Context(), true); err != nil {
		s.internalError(w, "hook token", err)
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "warn", "settings.requests", "Radarr/Sonarr webhook password replaced by "+p.User.Username, nil)
	s.requestSettingsJSON(w, r)
}

type targetJSON struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	Name      string          `json:"name"`
	BaseURL   string          `json:"baseUrl"`
	HasKey    bool            `json:"hasKey"`
	Is4K      bool            `json:"is4k"`
	IsDefault bool            `json:"isDefault"`
	Enabled   bool            `json:"enabled"`
	Options   json.RawMessage `json:"options"`
}

func toTargetJSON(t *domain.FulfilTarget) targetJSON {
	opts := json.RawMessage(t.Options)
	if len(opts) == 0 {
		opts = json.RawMessage("{}")
	}
	return targetJSON{t.ID, t.Kind, t.Name, t.BaseURL, t.SecretEnc != "", t.Is4K, t.IsDefault, t.Enabled, opts}
}

func (s *server) listTargets(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Requests().Targets(r.Context())
	if err != nil {
		s.internalError(w, "list targets", err)
		return
	}
	out := make([]targetJSON, len(list))
	for i, t := range list {
		out[i] = toTargetJSON(t)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) saveTarget(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in requests.TargetInput
		if !decodeJSON(w, r, &in) {
			return
		}
		id := ""
		if !create {
			id = r.PathValue("id")
		}
		t, err := s.Requests.SaveTarget(r.Context(), id, in)
		if err != nil {
			s.requestError(w, "save target", err)
			return
		}
		p := principal(r)
		s.Activity.Add(r.Context(), p.User.ID, "info", "settings.requests", "Request target "+t.Name+" saved by "+p.User.Username, nil)
		code := http.StatusOK
		if create {
			code = http.StatusCreated
		}
		writeJSON(w, code, toTargetJSON(t))
	}
}

func (s *server) deleteTarget(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.Requests().DeleteTarget(r.Context(), r.PathValue("id")); err != nil {
		s.requestError(w, "delete target", err)
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "settings.requests", "A request target was removed by "+p.User.Username, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) testTarget(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"` // use this target's stored key when apiKey is absent
		requests.TargetInput
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	info, err := s.Requests.TestTarget(r.Context(), in.ID, in.TargetInput)
	if err != nil {
		s.requestError(w, "test target", err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// ── admin: per-user rules ────────────────────────────────────────────────

func (s *server) userRequestRules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := s.Store.Users().Get(ctx, r.PathValue("id"))
	if err != nil {
		s.requestError(w, "get user", err)
		return
	}
	rules, err := s.Store.Requests().Rules(ctx, u.ID)
	if errors.Is(err, db.ErrNotFound) {
		rules, err = &domain.RequestRules{UserID: u.ID}, nil
	}
	if err != nil {
		s.internalError(w, "request rules", err)
		return
	}
	lim, err := s.Requests.Limits(ctx, u)
	if err != nil {
		s.internalError(w, "request limits", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rulesJSON{rules.CanRequest, rules.AutoApprove, rules.Can4K,
		rules.MovieQuota, rules.MovieDays, rules.ShowQuota, rules.ShowDays}, "limits": lim})
}

type rulesJSON struct {
	CanRequest  *bool `json:"canRequest"`
	AutoApprove *bool `json:"autoApprove"`
	Can4K       *bool `json:"can4k"`
	MovieQuota  *int  `json:"movieQuota"`
	MovieDays   *int  `json:"movieDays"`
	ShowQuota   *int  `json:"showQuota"`
	ShowDays    *int  `json:"showDays"`
}

func (s *server) putUserRequestRules(w http.ResponseWriter, r *http.Request) {
	var in rulesJSON
	if !decodeJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	u, err := s.Store.Users().Get(ctx, r.PathValue("id"))
	if err != nil {
		s.requestError(w, "get user", err)
		return
	}
	for _, q := range []*int{in.MovieQuota, in.ShowQuota} {
		if q != nil && (*q < 0 || *q > 1000) {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "quotas must be 0 (unlimited) to 1000")
			return
		}
	}
	for _, d := range []*int{in.MovieDays, in.ShowDays} {
		if d != nil && (*d < 1 || *d > 365) {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "quota periods must be 1 to 365 days")
			return
		}
	}
	rules := &domain.RequestRules{UserID: u.ID, CanRequest: in.CanRequest, AutoApprove: in.AutoApprove, Can4K: in.Can4K,
		MovieQuota: in.MovieQuota, MovieDays: in.MovieDays, ShowQuota: in.ShowQuota, ShowDays: in.ShowDays}
	if err := s.Store.Requests().SetRules(ctx, rules); err != nil {
		s.internalError(w, "save request rules", err)
		return
	}
	p := principal(r)
	s.Activity.Add(ctx, p.User.ID, "info", "users.request_rules", "Request rules of "+u.Username+" changed by "+p.User.Username, nil)
	s.userRequestRules(w, r)
}

// ── Radarr and Sonarr imports ────────────────────────────────────────────

// arrHook receives Radarr's and Sonarr's webhook ("Connect" → "Webhook",
// with this server's user name and password) and scans the library the
// files landed in.
func (s *server) arrHook(w http.ResponseWriter, r *http.Request) {
	_, pass, ok := r.BasicAuth()
	tok, err := s.Requests.HookToken(r.Context(), false)
	if err != nil {
		s.internalError(w, "hook token", err)
		return
	}
	if !ok || subtle.ConstantTimeCompare([]byte(pass), []byte(tok)) != 1 {
		w.Header().Set("WWW-Authenticate", `Basic realm="Muncher"`)
		writeError(w, http.StatusUnauthorized, "unauthenticated", "use the user name and password shown in Muncher's request settings")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "request body too large")
		return
	}
	res, err := s.Requests.HandleArrHook(r.Context(), body)
	if err != nil {
		s.requestError(w, "arr hook", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// ── issues ───────────────────────────────────────────────────────────────

func (s *server) listIssues(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := domain.IssueFilter{Status: q.Get("status"), ItemID: q.Get("itemId"),
		Limit: queryInt(r, "limit", 50, 1, 200), Offset: queryInt(r, "offset", 0, 0, 1_000_000)}
	if f.Status != "" && f.Status != domain.IssueOpen && f.Status != domain.IssueResolved {
		writeError(w, http.StatusBadRequest, "bad_request", "status must be open or resolved")
		return
	}
	list, err := s.Requests.Issues(r.Context(), principal(r).User, f)
	if err != nil {
		s.requestError(w, "list issues", err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) reportIssue(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind string `json:"kind"`
		Body string `json:"body"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	v, err := s.Requests.ReportIssue(r.Context(), principal(r).User, r.PathValue("id"), in.Kind, in.Body)
	if err != nil {
		s.requestError(w, "report issue", err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *server) getIssue(w http.ResponseWriter, r *http.Request) {
	v, err := s.Requests.Issue(r.Context(), principal(r).User, r.PathValue("id"))
	if err != nil {
		s.requestError(w, "get issue", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *server) commentIssue(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Body string `json:"body"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	v, err := s.Requests.Comment(r.Context(), principal(r).User, r.PathValue("id"), in.Body)
	if err != nil {
		s.requestError(w, "comment issue", err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *server) resolveIssue(resolved bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := s.Requests.SetResolved(r.Context(), principal(r).User, r.PathValue("id"), resolved)
		if err != nil {
			s.requestError(w, "resolve issue", err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
}

func (s *server) deleteIssue(w http.ResponseWriter, r *http.Request) {
	if err := s.Requests.DeleteIssue(r.Context(), r.PathValue("id")); err != nil {
		s.requestError(w, "delete issue", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── the Jellyfin-compatible API ──────────────────────────────────────────

func (s *server) getJellyfinSettings(w http.ResponseWriter, r *http.Request) {
	if s.Jellyfin == nil {
		writeError(w, http.StatusNotFound, "not_found", "not available")
		return
	}
	st, err := s.Jellyfin.Settings(r.Context())
	if err != nil {
		s.internalError(w, "jellyfin settings", err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *server) putJellyfinSettings(w http.ResponseWriter, r *http.Request) {
	if s.Jellyfin == nil {
		writeError(w, http.StatusNotFound, "not_found", "not available")
		return
	}
	var in struct {
		Enabled bool `json:"enabled"`
		Port    int  `json:"port"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	st, err := s.Jellyfin.Apply(r.Context(), JellyfinSettings{Enabled: in.Enabled, Port: in.Port})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	p := principal(r)
	what := "switched off"
	if in.Enabled {
		what = "switched on, port " + strconv.Itoa(in.Port)
	}
	s.Activity.Add(r.Context(), p.User.ID, "info", "settings.jellyfin", "Jellyfin-compatible API "+what+" by "+p.User.Username, nil)
	writeJSON(w, http.StatusOK, st)
}
