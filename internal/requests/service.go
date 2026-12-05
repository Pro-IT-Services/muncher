// Package requests lets users ask for movies and shows the server does not
// have, lets admins approve them, hands approved requests to Radarr, Sonarr
// or a webhook, and notices when the library gains them. It also keeps the
// issues users report about titles.
package requests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/events"
	"muncher/internal/jobs"
	"muncher/internal/metadata"
	"muncher/internal/notify"
	"muncher/internal/requests/fulfil"
	"muncher/internal/secrets"
)

// Job kinds and the scheduled task.
const (
	KindSend  = "requests.send"
	KindCheck = "requests.check"
	TaskCheck = "requests.check"
)

// Errors the API turns into answers.
var (
	ErrDisabled   = errors.New("requests are turned off on this server")
	ErrNotAllowed = errors.New("your account may not request titles")
	ErrNo4K       = errors.New("your account may not request 4K copies")
	ErrNoTMDb     = errors.New("the server has no TMDb key, which requests need")
	ErrAvailable  = errors.New("this title is already in the library")
	ErrNoSeasons  = errors.New("there is nothing left to request: every season is in the library or already requested")
	ErrState      = errors.New("the request cannot be changed in its current state")
	ErrForbidden  = errors.New("not your request")
	ErrBadInput   = errors.New("invalid request")
)

// RequestedError means the title was requested already; Request is that request.
type RequestedError struct{ Request *domain.Request }

func (e *RequestedError) Error() string { return "this title has already been requested" }

// QuotaError means the user has used up a quota.
type QuotaError struct {
	Quota, Days int
	What        string // movies or seasons
}

func (e *QuotaError) Error() string {
	return fmt.Sprintf("you can request %d %s every %d days, and you have reached that limit", e.Quota, e.What, e.Days)
}

// Service runs requests and issues.
type Service struct {
	Store  db.Store
	Box    *secrets.Box
	Log    *slog.Logger
	Bus    *events.Bus
	Runner *jobs.Runner
	Meta   *metadata.Refresher // TMDb client and settings
	Notify *notify.Service
	// Rescan scans a library (Radarr or Sonarr reported an import).
	Rescan func(ctx context.Context, libraryID string)

	createMu sync.Mutex // one Create at a time: quotas and duplicates are checked, then written
}

// Register adds the job kinds and the periodic check.
func (s *Service) Register(run *jobs.Runner, sch *jobs.Scheduler) {
	run.Register(KindSend, jobs.KindConfig{
		Concurrency: 2,
		Timeout:     2 * time.Minute,
		Handler: func(ctx context.Context, j *domain.Job, _ *jobs.Progress) error {
			var p struct {
				RequestID string `json:"requestId"`
			}
			if err := json.Unmarshal([]byte(j.Payload), &p); err != nil {
				return jobs.Permanent(err)
			}
			return s.send(ctx, p.RequestID, j.Attempts >= j.MaxAttempts)
		},
	})
	run.Register(KindCheck, jobs.KindConfig{
		Timeout: 30 * time.Minute,
		Handler: func(ctx context.Context, _ *domain.Job, _ *jobs.Progress) error {
			if err := s.SyncFulfilments(ctx); err != nil {
				s.Log.Warn("checking on Radarr and Sonarr", "err", err)
			}
			_, err := s.CheckAvailability(ctx)
			return err
		},
	})
	sch.Register(jobs.TaskDef{
		Key: TaskCheck, Kind: KindCheck, Interval: 10 * time.Minute, Enabled: true,
		Description: "Ask Radarr and Sonarr how requests are getting on, and mark requests whose titles arrived as available",
	})
}

func (s *Service) client(ctx context.Context) (*metadata.TMDb, metadata.Settings, error) {
	c, st, err := s.Meta.Client(ctx)
	if err != nil {
		return nil, st, err
	}
	if c == nil {
		return nil, st, ErrNoTMDb
	}
	return c, st, nil
}

// publish tells the requester's and the admins' open pages about a change.
func (s *Service) publish(r *domain.Request) {
	if s.Bus == nil {
		return
	}
	data := map[string]any{"id": r.ID, "status": r.Status}
	if r.RequestedBy != "" {
		s.Bus.Publish(events.Event{Type: "request", Data: data, UserID: r.RequestedBy})
	}
	s.Bus.Publish(events.Event{Type: "request", Data: data, AdminOnly: true})
}

func (s *Service) tell(ctx context.Context, userID, kind, title, body, link string) {
	if s.Notify == nil || userID == "" {
		return
	}
	if err := s.Notify.Send(ctx, userID, kind, title, body, link); err != nil {
		s.Log.Warn("notify", "err", err)
	}
}

// CreateInput is a new request.
type CreateInput struct {
	MediaType string `json:"mediaType"`
	TmdbID    int    `json:"tmdbId"`
	// Seasons to request; empty asks for every season not yet here.
	Seasons []int  `json:"seasons"`
	Is4K    bool   `json:"is4k"`
	Note    string `json:"note"`
}

// Create files a request. It is approved at once when the user's rules say
// so, and refused when the title is here, already requested, or over quota.
func (s *Service) Create(ctx context.Context, u *domain.User, in CreateInput) (*domain.Request, error) {
	in.Note = strings.TrimSpace(in.Note)
	if (in.MediaType != domain.MediaMovie && in.MediaType != domain.MediaShow) || in.TmdbID <= 0 || len(in.Note) > 500 {
		return nil, ErrBadInput
	}
	// Two requests sent at once must not both pass the quota and the
	// duplicate checks before either is saved.
	s.createMu.Lock()
	defer s.createMu.Unlock()
	lim, err := s.Limits(ctx, u)
	if err != nil {
		return nil, err
	}
	switch {
	case !lim.Enabled:
		return nil, ErrDisabled
	case !lim.CanRequest:
		return nil, ErrNotAllowed
	case in.Is4K && !lim.Can4K:
		return nil, ErrNo4K
	}
	client, _, err := s.client(ctx)
	if err != nil {
		return nil, err
	}
	r := &domain.Request{RequestedBy: u.ID, MediaType: in.MediaType, TmdbID: in.TmdbID, Is4K: in.Is4K,
		Status: domain.RequestPending, Note: in.Note}
	open, err := s.Store.Requests().List(ctx, domain.RequestFilter{MediaType: in.MediaType, TmdbID: in.TmdbID, Limit: 200})
	if err != nil {
		return nil, err
	}
	if in.MediaType == domain.MediaMovie {
		m, err := client.Movie(ctx, strconv.Itoa(in.TmdbID))
		if err != nil {
			return nil, s.tmdbErr(err)
		}
		fillFromMeta(r, m)
		if item, _, err := s.inLibrary(ctx, r, u.ID); err != nil {
			return nil, err
		} else if item != "" {
			return nil, ErrAvailable
		}
		for _, o := range open {
			if o.Is4K == in.Is4K && (domain.RequestOpen(o.Status) || o.Status == domain.RequestAvailable) {
				return nil, &RequestedError{o}
			}
		}
		if lim.MovieQuota > 0 && lim.MoviesUsed+1 > lim.MovieQuota {
			return nil, &QuotaError{lim.MovieQuota, lim.MovieDays, "movies"}
		}
	} else {
		m, err := client.Show(ctx, strconv.Itoa(in.TmdbID))
		if err != nil {
			return nil, s.tmdbErr(err)
		}
		fillFromMeta(r, m)
		have, err := s.seasonsHere(ctx, r)
		if err != nil {
			return nil, err
		}
		taken := map[int]*domain.Request{}
		for _, o := range open {
			if o.Is4K != in.Is4K || !(domain.RequestOpen(o.Status) || o.Status == domain.RequestAvailable) {
				continue
			}
			for _, se := range o.Seasons {
				if se.Status != domain.RequestDeclined {
					taken[se.Number] = o
				}
			}
		}
		known := map[int]bool{}
		for _, se := range m.Seasons {
			if se.Number > 0 || len(in.Seasons) > 0 { // specials only when asked for
				known[se.Number] = true
			}
		}
		want := in.Seasons
		if len(want) == 0 {
			for _, se := range m.Seasons {
				if se.Number > 0 {
					want = append(want, se.Number)
				}
			}
		}
		seen := map[int]bool{}
		var lastTaken *domain.Request
		for _, n := range want {
			if seen[n] {
				continue
			}
			seen[n] = true
			if !known[n] {
				return nil, fmt.Errorf("%w: TMDb knows no season %d of this show", ErrBadInput, n)
			}
			if have[n] {
				continue
			}
			if o := taken[n]; o != nil {
				lastTaken = o
				continue
			}
			r.Seasons = append(r.Seasons, domain.RequestSeason{Number: n, Status: domain.RequestPending})
		}
		if len(r.Seasons) == 0 {
			if lastTaken != nil {
				return nil, &RequestedError{lastTaken}
			}
			return nil, ErrNoSeasons
		}
		if lim.ShowQuota > 0 && lim.SeasonsUsed+len(r.Seasons) > lim.ShowQuota {
			return nil, &QuotaError{lim.ShowQuota, lim.ShowDays, "seasons"}
		}
	}
	if err := s.Store.InTx(ctx, func(tx db.Repos) error { return tx.Requests().Insert(ctx, r) }); err != nil {
		return nil, err
	}
	s.Log.Info("title requested", "request", r.ID, "title", r.Title, "user", u.Username)
	if lim.AutoApprove {
		return s.approve(ctx, r, u.ID, ApproveInput{}, true)
	}
	if s.Notify != nil {
		s.Notify.ToAdminsKind(ctx, notify.KindAdminRequest, "New request: "+displayTitle(r), u.DisplayName+" asked for it.", "/requests")
	}
	s.publish(r)
	return s.Store.Requests().Get(ctx, r.ID)
}

func (s *Service) tmdbErr(err error) error {
	if strings.Contains(err.Error(), "not found") {
		return fmt.Errorf("%w: TMDb does not know this title", ErrBadInput)
	}
	return err
}

func fillFromMeta(r *domain.Request, m *metadata.ItemMeta) {
	r.Title = m.Title
	if m.Year > 0 {
		y := m.Year
		r.Year = &y
	}
	r.ImdbID = m.IDs[domain.ProviderIMDb]
	if v, err := strconv.Atoi(m.IDs[domain.ProviderTVDB]); err == nil && v > 0 {
		r.TvdbID = &v
	}
	for _, im := range m.Images {
		if im.Kind == "poster" {
			if i := strings.LastIndex(im.URL, "/"); i >= 0 {
				r.PosterPath = im.URL[i:] // TMDb file name; the size is chosen when shown
			}
			break
		}
	}
}

func displayTitle(r *domain.Request) string {
	t := r.Title
	if r.Year != nil {
		t += fmt.Sprintf(" (%d)", *r.Year)
	}
	if r.MediaType == domain.MediaShow && len(r.Seasons) > 0 {
		t += ", " + seasonList(r.Seasons)
	}
	if r.Is4K {
		t += " in 4K"
	}
	return t
}

func seasonList(ss []domain.RequestSeason) string {
	if len(ss) == 1 {
		return fmt.Sprintf("season %d", ss[0].Number)
	}
	parts := make([]string, len(ss))
	for i, se := range ss {
		parts[i] = strconv.Itoa(se.Number)
	}
	return "seasons " + strings.Join(parts, ", ")
}

// ApproveInput is an admin's choice when approving.
type ApproveInput struct {
	TargetID string          `json:"targetId"` // empty: the default for the kind
	Options  *fulfil.Options `json:"options"`  // overrides for this request only
	Is4K     *bool           `json:"is4k"`
}

// Approve accepts a pending (or declined) request and sends it on.
func (s *Service) Approve(ctx context.Context, admin *domain.User, id string, in ApproveInput) (*domain.Request, error) {
	r, err := s.Store.Requests().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.Status != domain.RequestPending && r.Status != domain.RequestDeclined {
		return nil, ErrState
	}
	return s.approve(ctx, r, admin.ID, in, false)
}

func (s *Service) approve(ctx context.Context, r *domain.Request, by string, in ApproveInput, auto bool) (*domain.Request, error) {
	if in.Is4K != nil {
		r.Is4K = *in.Is4K
	}
	target, err := s.pickTarget(ctx, r, in.TargetID)
	if err != nil {
		return nil, err
	}
	now := db.Now()
	r.Status, r.DecidedBy, r.DecidedAt, r.DeclineReason = domain.RequestApproved, by, &now, ""
	r.TargetID, r.TargetOptions = "", "{}"
	if target != nil {
		r.TargetID = target.ID
	}
	if in.Options != nil {
		b, _ := json.Marshal(in.Options)
		r.TargetOptions = string(b)
	}
	err = s.Store.InTx(ctx, func(tx db.Repos) error {
		if err := tx.Requests().Decide(ctx, r); err != nil {
			return err
		}
		for _, se := range r.Seasons {
			if err := tx.Requests().SetSeasonStatus(ctx, r.ID, se.Number, domain.RequestApproved); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !auto {
		body := "It will be added to the library."
		if target == nil {
			body = "An admin will add it to the library."
		}
		s.tell(ctx, r.RequestedBy, "request.approved", "Request approved: "+displayTitle(r), body, "/requests")
	}
	s.publish(r)
	// It may be here already (added by hand meanwhile). Checked before it is
	// sent: the send job moves it on to processing, and a check afterwards,
	// with this copy of the request, could set it back.
	if _, err := s.checkOne(ctx, r, map[string]map[int]int{}); err != nil {
		s.Log.Warn("checking a new request against the library", "err", err)
	}
	if target != nil {
		if err := s.queueSend(ctx, r.ID); err != nil {
			return nil, err
		}
	}
	return s.Store.Requests().Get(ctx, r.ID)
}

// pickTarget finds where a request goes: the chosen target, else the
// default Radarr (movies) or Sonarr (shows) of the right quality, else the
// default webhook. None means an admin handles it by hand.
func (s *Service) pickTarget(ctx context.Context, r *domain.Request, id string) (*domain.FulfilTarget, error) {
	if id != "" {
		t, err := s.Store.Requests().GetTarget(ctx, id)
		if errors.Is(err, db.ErrNotFound) {
			return nil, fmt.Errorf("%w: no such target", ErrBadInput)
		}
		if err != nil {
			return nil, err
		}
		if !t.Enabled {
			return nil, fmt.Errorf("%w: that target is switched off", ErrBadInput)
		}
		if (t.Kind == domain.TargetRadarr && r.MediaType != domain.MediaMovie) ||
			(t.Kind == domain.TargetSonarr && r.MediaType != domain.MediaShow) {
			return nil, fmt.Errorf("%w: Radarr takes movies and Sonarr takes shows", ErrBadInput)
		}
		return t, nil
	}
	targets, err := s.Store.Requests().Targets(ctx)
	if err != nil {
		return nil, err
	}
	kind := domain.TargetRadarr
	if r.MediaType == domain.MediaShow {
		kind = domain.TargetSonarr
	}
	var fallback *domain.FulfilTarget
	for _, t := range targets {
		if !t.Enabled || !t.IsDefault {
			continue
		}
		if t.Kind == kind && t.Is4K == r.Is4K {
			return t, nil
		}
		if t.Kind == domain.TargetWebhook && fallback == nil {
			fallback = t
		}
	}
	return fallback, nil
}

func (s *Service) queueSend(ctx context.Context, id string) error {
	_, _, err := s.Runner.Enqueue(ctx, KindSend, map[string]string{"requestId": id},
		jobs.Options{DedupeKey: "request-send:" + id, Priority: 5, MaxAttempts: 4})
	return err
}

// Decline turns a pending request down, with an optional reason for the requester.
func (s *Service) Decline(ctx context.Context, admin *domain.User, id, reason string) (*domain.Request, error) {
	reason = strings.TrimSpace(reason)
	if len(reason) > 500 {
		return nil, ErrBadInput
	}
	r, err := s.Store.Requests().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.Status != domain.RequestPending {
		return nil, ErrState
	}
	now := db.Now()
	r.Status, r.DecidedBy, r.DecidedAt, r.DeclineReason = domain.RequestDeclined, admin.ID, &now, reason
	err = s.Store.InTx(ctx, func(tx db.Repos) error {
		if err := tx.Requests().Decide(ctx, r); err != nil {
			return err
		}
		for _, se := range r.Seasons {
			if err := tx.Requests().SetSeasonStatus(ctx, r.ID, se.Number, domain.RequestDeclined); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	body := reason
	if body == "" {
		body = "No reason was given."
	}
	s.tell(ctx, r.RequestedBy, "request.declined", "Request declined: "+displayTitle(r), body, "/requests")
	s.publish(r)
	return s.Store.Requests().Get(ctx, r.ID)
}

// Retry sends a failed request again, or an approved one to another target.
func (s *Service) Retry(ctx context.Context, id string, in ApproveInput) (*domain.Request, error) {
	r, err := s.Store.Requests().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.Status != domain.RequestFailed && r.Status != domain.RequestApproved && r.Status != domain.RequestProcessing {
		return nil, ErrState
	}
	return s.approve(ctx, r, r.DecidedBy, in, true)
}

// MarkAvailable closes a request an admin handled by hand.
func (s *Service) MarkAvailable(ctx context.Context, id string) (*domain.Request, error) {
	r, err := s.Store.Requests().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !domain.RequestOpen(r.Status) {
		return nil, ErrState
	}
	now := db.Now()
	err = s.Store.InTx(ctx, func(tx db.Repos) error {
		for _, se := range r.Seasons {
			if err := tx.Requests().SetSeasonStatus(ctx, r.ID, se.Number, domain.RequestAvailable); err != nil {
				return err
			}
		}
		return tx.Requests().SetStatus(ctx, r.ID, domain.RequestAvailable, r.ItemID, &now)
	})
	if err != nil {
		return nil, err
	}
	r.Status = domain.RequestAvailable
	s.tell(ctx, r.RequestedBy, "request.available", "Now available: "+displayTitle(r), "", "/requests")
	s.publish(r)
	return s.Store.Requests().Get(ctx, r.ID)
}

// Delete removes a request: requesters may withdraw their own while it is
// pending; admins may remove any.
func (s *Service) Delete(ctx context.Context, u *domain.User, id string) error {
	r, err := s.Store.Requests().Get(ctx, id)
	if err != nil {
		return err
	}
	if !u.Role.IsAdmin() {
		if r.RequestedBy != u.ID {
			return ErrForbidden
		}
		if r.Status != domain.RequestPending {
			return ErrState
		}
	}
	if err := s.Store.Requests().Delete(ctx, id); err != nil {
		return err
	}
	r.Status = "deleted"
	s.publish(r)
	return nil
}

// ── sending ──────────────────────────────────────────────────────────────

// TargetConfig decrypts a stored target into something that can connect.
func (s *Service) TargetConfig(t *domain.FulfilTarget) (fulfil.Config, fulfil.Options, error) {
	var opts fulfil.Options
	if t.Options != "" {
		if err := json.Unmarshal([]byte(t.Options), &opts); err != nil {
			return fulfil.Config{}, opts, err
		}
	}
	secret := ""
	if t.SecretEnc != "" {
		v, err := s.Box.Decrypt(t.SecretEnc)
		if err != nil {
			return fulfil.Config{}, opts, errors.New("the stored key cannot be read (the server's key file changed); enter it again")
		}
		secret = v
	}
	return fulfil.Config{Kind: t.Kind, BaseURL: t.BaseURL, Secret: secret}, opts, nil
}

func toFulfil(r *domain.Request) fulfil.Request {
	out := fulfil.Request{ID: r.ID, MediaType: r.MediaType, TmdbID: r.TmdbID, ImdbID: r.ImdbID, Title: r.Title,
		Is4K: r.Is4K, RequestedBy: r.RequesterName}
	if r.TvdbID != nil {
		out.TvdbID = *r.TvdbID
	}
	if r.Year != nil {
		out.Year = *r.Year
	}
	for _, se := range r.Seasons {
		if se.Status != domain.RequestDeclined {
			out.Seasons = append(out.Seasons, se.Number)
		}
	}
	return out
}

// transient reports whether trying again later might help.
func transient(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "could not reach") || strings.Contains(msg, "HTTP 5") ||
		errors.Is(err, context.DeadlineExceeded)
}

// send hands a request to its target. last is true on the job's final try.
func (s *Service) send(ctx context.Context, id string, last bool) error {
	r, err := s.Store.Requests().Get(ctx, id)
	if errors.Is(err, db.ErrNotFound) {
		return nil // withdrawn meanwhile
	}
	if err != nil {
		return err
	}
	if r.Status != domain.RequestApproved && r.Status != domain.RequestFailed && r.Status != domain.RequestProcessing {
		return nil
	}
	fail := func(t *domain.FulfilTarget, cause error) error {
		f := &domain.Fulfilment{RequestID: r.ID, State: domain.FulfilFailed, LastError: cause.Error()}
		if t != nil {
			f.TargetID, f.TargetName = t.ID, t.Name
		}
		if err := s.Store.Requests().AddFulfilment(ctx, f); err != nil {
			return err
		}
		if err := s.Store.Requests().SetStatus(ctx, r.ID, domain.RequestFailed, r.ItemID, nil); err != nil {
			return err
		}
		r.Status = domain.RequestFailed
		s.publish(r)
		s.Log.Warn("a request could not be sent", "request", r.ID, "title", r.Title, "err", cause)
		return jobs.Permanent(fmt.Errorf("%s: %w", r.Title, cause)) // admins hear of failed jobs
	}
	if r.TargetID == "" {
		return nil // handled by hand
	}
	t, err := s.Store.Requests().GetTarget(ctx, r.TargetID)
	if errors.Is(err, db.ErrNotFound) {
		return fail(nil, errors.New("the target was removed"))
	}
	if err != nil {
		return err
	}
	if !t.Enabled {
		return fail(t, errors.New("the target is switched off"))
	}
	cfg, opts, err := s.TargetConfig(t)
	if err != nil {
		return fail(t, err)
	}
	if r.TargetOptions != "" && r.TargetOptions != "{}" {
		var over fulfil.Options
		if err := json.Unmarshal([]byte(r.TargetOptions), &over); err == nil {
			opts = opts.Merge(over)
		}
	}
	// Sonarr needs TheTVDB's id; TMDb may have learnt it since the request.
	if r.MediaType == domain.MediaShow && r.TvdbID == nil && t.Kind == domain.TargetSonarr {
		if client, _, err := s.client(ctx); err == nil {
			if m, err := client.Show(metadata.Fresh(ctx), strconv.Itoa(r.TmdbID)); err == nil {
				fillFromMeta(r, m)
				if r.TvdbID != nil {
					_ = s.Store.Requests().SetExternalIDs(ctx, r.ID, r.TvdbID, r.ImdbID)
				}
			}
		}
	}
	target, err := fulfil.New(cfg)
	if err != nil {
		return fail(t, err)
	}
	ref, detail, err := target.Send(ctx, toFulfil(r), opts)
	if err != nil {
		if transient(err) && !last {
			return err // the job runner tries again
		}
		return fail(t, err)
	}
	now := db.Now()
	f := &domain.Fulfilment{RequestID: r.ID, TargetID: t.ID, TargetName: t.Name, ExternalRef: ref, State: domain.FulfilSent,
		Detail: detail, LastCheckedAt: &now}
	err = s.Store.InTx(ctx, func(tx db.Repos) error {
		if err := tx.Requests().AddFulfilment(ctx, f); err != nil {
			return err
		}
		for _, se := range r.Seasons {
			if se.Status == domain.RequestApproved || se.Status == domain.RequestFailed || se.Status == domain.RequestPending {
				if err := tx.Requests().SetSeasonStatus(ctx, r.ID, se.Number, domain.RequestProcessing); err != nil {
					return err
				}
			}
		}
		return tx.Requests().SetStatus(ctx, r.ID, domain.RequestProcessing, r.ItemID, nil)
	})
	if err != nil {
		return err
	}
	r.Status = domain.RequestProcessing
	s.Log.Info("request sent", "request", r.ID, "title", r.Title, "target", t.Name, "ref", ref)
	s.publish(r)
	return nil
}
