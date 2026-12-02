package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x repos) Requests() db.RequestRepo  { return requestRepo(x) }
func (s *Store) Requests() db.RequestRepo { return s.rp().Requests() }
func (x repos) Issues() db.IssueRepo      { return issueRepo(x) }
func (s *Store) Issues() db.IssueRepo     { return s.rp().Issues() }

type requestRepo repos

// ── targets ──────────────────────────────────────────────────────────────

func toTarget(t gen.FulfilTarget) *domain.FulfilTarget {
	return &domain.FulfilTarget{ID: t.ID.String(), Kind: t.Kind, Name: t.Name, BaseURL: t.BaseUrl, SecretEnc: t.SecretEnc,
		Is4K: t.Is4k, IsDefault: t.IsDefault, Enabled: t.Enabled, Options: t.Options,
		CreatedAt: db.FromMillis(t.CreatedAt), UpdatedAt: db.FromMillis(t.UpdatedAt)}
}

func (x requestRepo) clearOtherDefaults(ctx context.Context, t *domain.FulfilTarget, id uuid.UUID) error {
	if !t.IsDefault {
		return nil
	}
	return mapErr(x.q.ClearOtherDefaultTargets(ctx, gen.ClearOtherDefaultTargetsParams{Kind: t.Kind, Is4k: t.Is4K, ID: id}))
}

func (x requestRepo) InsertTarget(ctx context.Context, t *domain.FulfilTarget) error {
	if t.ID == "" {
		t.ID = db.NewID()
	}
	id, err := mustID(t.ID)
	if err != nil {
		return err
	}
	now := db.Now()
	t.CreatedAt, t.UpdatedAt = now, now
	if t.Options == "" {
		t.Options = "{}"
	}
	if err := x.q.InsertTarget(ctx, gen.InsertTargetParams{ID: id, Kind: t.Kind, Name: t.Name, BaseUrl: t.BaseURL,
		SecretEnc: t.SecretEnc, Is4k: t.Is4K, IsDefault: t.IsDefault, Enabled: t.Enabled, Options: t.Options,
		CreatedAt: db.Millis(now), UpdatedAt: db.Millis(now)}); err != nil {
		return mapErr(err)
	}
	return x.clearOtherDefaults(ctx, t, id)
}

func (x requestRepo) UpdateTarget(ctx context.Context, t *domain.FulfilTarget) error {
	id, err := mustID(t.ID)
	if err != nil {
		return err
	}
	t.UpdatedAt = db.Now()
	if t.Options == "" {
		t.Options = "{}"
	}
	n, err := x.q.UpdateTarget(ctx, gen.UpdateTargetParams{Name: t.Name, BaseUrl: t.BaseURL, SecretEnc: t.SecretEnc,
		Is4k: t.Is4K, IsDefault: t.IsDefault, Enabled: t.Enabled, Options: t.Options, UpdatedAt: db.Millis(t.UpdatedAt), ID: id})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return x.clearOtherDefaults(ctx, t, id)
}

func (x requestRepo) DeleteTarget(ctx context.Context, id string) error {
	u, err := mustID(id)
	if err != nil {
		return err
	}
	n, err := x.q.DeleteTarget(ctx, u)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x requestRepo) GetTarget(ctx context.Context, id string) (*domain.FulfilTarget, error) {
	u, err := mustID(id)
	if err != nil {
		return nil, err
	}
	t, err := x.q.GetTarget(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	return toTarget(t), nil
}

func (x requestRepo) Targets(ctx context.Context) ([]*domain.FulfilTarget, error) {
	rows, err := x.q.ListTargets(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.FulfilTarget, len(rows))
	for i, t := range rows {
		out[i] = toTarget(t)
	}
	return out, nil
}

// ── requests ─────────────────────────────────────────────────────────────

func toRequest(r gen.Request, requester string) *domain.Request {
	return &domain.Request{ID: r.ID.String(), RequestedBy: idStr(r.RequestedBy), MediaType: r.MediaType, TmdbID: int(r.TmdbID),
		TvdbID: fromI32(r.TvdbID), ImdbID: r.ImdbID, Title: r.Title, Year: fromI32(r.Year), PosterPath: r.PosterPath,
		Is4K: r.Is4k, Status: r.Status, Note: r.Note, DecidedBy: idStr(r.DecidedBy), DecidedAt: tptr(r.DecidedAt),
		DeclineReason: r.DeclineReason, TargetID: idStr(r.TargetID), TargetOptions: r.TargetOptions, ItemID: idStr(r.ItemID),
		CreatedAt: db.FromMillis(r.CreatedAt), UpdatedAt: db.FromMillis(r.UpdatedAt), AvailableAt: tptr(r.AvailableAt),
		RequesterName: requester, Seasons: []domain.RequestSeason{}}
}

func (x requestRepo) Insert(ctx context.Context, r *domain.Request) error {
	if r.ID == "" {
		r.ID = db.NewID()
	}
	id, err := mustID(r.ID)
	if err != nil {
		return err
	}
	by, err := optID(r.RequestedBy)
	if err != nil {
		return err
	}
	decided, err := optID(r.DecidedBy)
	if err != nil {
		return err
	}
	target, err := optID(r.TargetID)
	if err != nil {
		return err
	}
	item, err := optID(r.ItemID)
	if err != nil {
		return err
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = db.Now()
	}
	r.UpdatedAt = r.CreatedAt
	if r.TargetOptions == "" {
		r.TargetOptions = "{}"
	}
	if err := x.q.InsertRequest(ctx, gen.InsertRequestParams{ID: id, RequestedBy: by, MediaType: r.MediaType,
		TmdbID: int32(r.TmdbID), TvdbID: i32(r.TvdbID), ImdbID: r.ImdbID, Title: r.Title, Year: i32(r.Year),
		PosterPath: r.PosterPath, Is4k: r.Is4K, Status: r.Status, Note: r.Note, DecidedBy: decided,
		DecidedAt: optMs(r.DecidedAt), TargetID: target, TargetOptions: r.TargetOptions, ItemID: item,
		CreatedAt: db.Millis(r.CreatedAt), UpdatedAt: db.Millis(r.UpdatedAt)}); err != nil {
		return mapErr(err)
	}
	for _, s := range r.Seasons {
		if err := x.q.InsertRequestSeason(ctx, gen.InsertRequestSeasonParams{RequestID: id, SeasonNumber: int32(s.Number),
			Status: s.Status}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x requestRepo) seasons(ctx context.Context, r *domain.Request, id uuid.UUID) error {
	rows, err := x.q.ListRequestSeasons(ctx, id)
	if err != nil {
		return mapErr(err)
	}
	for _, s := range rows {
		r.Seasons = append(r.Seasons, domain.RequestSeason{Number: int(s.SeasonNumber), Status: s.Status})
	}
	return nil
}

func (x requestRepo) Get(ctx context.Context, id string) (*domain.Request, error) {
	u, err := mustID(id)
	if err != nil {
		return nil, err
	}
	row, err := x.q.GetRequest(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	r := toRequest(gen.Request{ID: row.ID, RequestedBy: row.RequestedBy, MediaType: row.MediaType, TmdbID: row.TmdbID,
		TvdbID: row.TvdbID, ImdbID: row.ImdbID, Title: row.Title, Year: row.Year, PosterPath: row.PosterPath, Is4k: row.Is4k,
		Status: row.Status, Note: row.Note, DecidedBy: row.DecidedBy, DecidedAt: row.DecidedAt, DeclineReason: row.DeclineReason,
		TargetID: row.TargetID, TargetOptions: row.TargetOptions, ItemID: row.ItemID, CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt, AvailableAt: row.AvailableAt}, row.RequesterName)
	return r, x.seasons(ctx, r, row.ID)
}

func (x requestRepo) List(ctx context.Context, f domain.RequestFilter) ([]*domain.Request, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.UserID != "" {
		if _, ok := pid(f.UserID); !ok {
			return []*domain.Request{}, nil
		}
	}
	rows, err := x.q.ListRequests(ctx, gen.ListRequestsParams{UserFilter: f.UserID, Status: f.Status, MediaType: f.MediaType,
		TmdbID: int32(f.TmdbID), RowLimit: int32(f.Limit), RowOffset: int32(f.Offset)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Request, len(rows))
	for i, row := range rows {
		out[i] = toRequest(gen.Request{ID: row.ID, RequestedBy: row.RequestedBy, MediaType: row.MediaType, TmdbID: row.TmdbID,
			TvdbID: row.TvdbID, ImdbID: row.ImdbID, Title: row.Title, Year: row.Year, PosterPath: row.PosterPath, Is4k: row.Is4k,
			Status: row.Status, Note: row.Note, DecidedBy: row.DecidedBy, DecidedAt: row.DecidedAt, DeclineReason: row.DeclineReason,
			TargetID: row.TargetID, TargetOptions: row.TargetOptions, ItemID: row.ItemID, CreatedAt: row.CreatedAt,
			UpdatedAt: row.UpdatedAt, AvailableAt: row.AvailableAt}, row.RequesterName)
		if err := x.seasons(ctx, out[i], row.ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (x requestRepo) Count(ctx context.Context, f domain.RequestFilter) (int64, error) {
	if f.UserID != "" {
		if _, ok := pid(f.UserID); !ok {
			return 0, nil
		}
	}
	n, err := x.q.CountRequests(ctx, gen.CountRequestsParams{UserFilter: f.UserID, Status: f.Status, MediaType: f.MediaType,
		TmdbID: int32(f.TmdbID)})
	return n, mapErr(err)
}

func (x requestRepo) SetStatus(ctx context.Context, id, status, itemID string, availableAt *time.Time) error {
	u, err := mustID(id)
	if err != nil {
		return err
	}
	item, err := optID(itemID)
	if err != nil {
		return err
	}
	n, err := x.q.SetRequestStatus(ctx, gen.SetRequestStatusParams{Status: status, ItemID: item, AvailableAt: optMs(availableAt),
		UpdatedAt: db.Millis(db.Now()), ID: u})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x requestRepo) Decide(ctx context.Context, r *domain.Request) error {
	u, err := mustID(r.ID)
	if err != nil {
		return err
	}
	by, err := optID(r.DecidedBy)
	if err != nil {
		return err
	}
	target, err := optID(r.TargetID)
	if err != nil {
		return err
	}
	r.UpdatedAt = db.Now()
	if r.TargetOptions == "" {
		r.TargetOptions = "{}"
	}
	n, err := x.q.DecideRequest(ctx, gen.DecideRequestParams{Status: r.Status, DecidedBy: by, DecidedAt: optMs(r.DecidedAt),
		DeclineReason: r.DeclineReason, TargetID: target, TargetOptions: r.TargetOptions, Is4k: r.Is4K,
		UpdatedAt: db.Millis(r.UpdatedAt), ID: u})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x requestRepo) SetExternalIDs(ctx context.Context, id string, tvdbID *int, imdbID string) error {
	u, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.SetRequestExternalIDs(ctx, gen.SetRequestExternalIDsParams{TvdbID: i32(tvdbID), ImdbID: imdbID, ID: u}))
}

func (x requestRepo) SetSeasonStatus(ctx context.Context, id string, season int, status string) error {
	u, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.SetRequestSeasonStatus(ctx, gen.SetRequestSeasonStatusParams{Status: status, RequestID: u,
		SeasonNumber: int32(season)}))
}

func (x requestRepo) Delete(ctx context.Context, id string) error {
	u, err := mustID(id)
	if err != nil {
		return err
	}
	n, err := x.q.DeleteRequest(ctx, u)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x requestRepo) CountMoviesSince(ctx context.Context, userID string, since time.Time) (int64, error) {
	u, err := optID(userID)
	if err != nil {
		return 0, nil
	}
	n, err := x.q.CountUserMovieRequestsSince(ctx, gen.CountUserMovieRequestsSinceParams{UserID: u, Since: db.Millis(since)})
	return n, mapErr(err)
}

func (x requestRepo) CountSeasonsSince(ctx context.Context, userID string, since time.Time) (int64, error) {
	u, err := optID(userID)
	if err != nil {
		return 0, nil
	}
	n, err := x.q.CountUserSeasonsSince(ctx, gen.CountUserSeasonsSinceParams{UserID: u, Since: db.Millis(since)})
	return n, mapErr(err)
}

// ── fulfilments ──────────────────────────────────────────────────────────

func (x requestRepo) AddFulfilment(ctx context.Context, f *domain.Fulfilment) error {
	if f.ID == "" {
		f.ID = db.NewID()
	}
	if f.CreatedAt.IsZero() {
		f.CreatedAt = db.Now()
	}
	id, err := mustID(f.ID)
	if err != nil {
		return err
	}
	req, err := mustID(f.RequestID)
	if err != nil {
		return err
	}
	target, err := optID(f.TargetID)
	if err != nil {
		return err
	}
	return mapErr(x.q.InsertFulfilment(ctx, gen.InsertFulfilmentParams{ID: id, RequestID: req, TargetID: target,
		TargetName: f.TargetName, ExternalRef: f.ExternalRef, State: f.State, Detail: f.Detail, LastError: f.LastError,
		CreatedAt: db.Millis(f.CreatedAt), LastCheckedAt: optMs(f.LastCheckedAt)}))
}

func (x requestRepo) UpdateFulfilment(ctx context.Context, f *domain.Fulfilment) error {
	id, err := mustID(f.ID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpdateFulfilment(ctx, gen.UpdateFulfilmentParams{ExternalRef: f.ExternalRef, State: f.State,
		Detail: f.Detail, LastError: f.LastError, LastCheckedAt: optMs(f.LastCheckedAt), ID: id}))
}

func (x requestRepo) Fulfilments(ctx context.Context, requestID string) ([]*domain.Fulfilment, error) {
	u, err := mustID(requestID)
	if err != nil {
		return []*domain.Fulfilment{}, nil
	}
	rows, err := x.q.ListFulfilments(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Fulfilment, len(rows))
	for i, f := range rows {
		out[i] = &domain.Fulfilment{ID: f.ID.String(), RequestID: f.RequestID.String(), TargetID: idStr(f.TargetID),
			TargetName: f.TargetName, ExternalRef: f.ExternalRef, State: f.State, Detail: f.Detail, LastError: f.LastError,
			CreatedAt: db.FromMillis(f.CreatedAt), LastCheckedAt: tptr(f.LastCheckedAt)}
	}
	return out, nil
}

// ── rules ────────────────────────────────────────────────────────────────

func (x requestRepo) Rules(ctx context.Context, userID string) (*domain.RequestRules, error) {
	u, err := mustID(userID)
	if err != nil {
		return nil, err
	}
	r, err := x.q.GetRequestRules(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.RequestRules{UserID: r.UserID.String(), CanRequest: r.CanRequest, AutoApprove: r.AutoApprove,
		Can4K: r.Can4k, MovieQuota: fromI32(r.MovieQuota), MovieDays: fromI32(r.MovieDays), ShowQuota: fromI32(r.ShowQuota),
		ShowDays: fromI32(r.ShowDays), UpdatedAt: db.FromMillis(r.UpdatedAt)}, nil
}

func (x requestRepo) SetRules(ctx context.Context, r *domain.RequestRules) error {
	u, err := mustID(r.UserID)
	if err != nil {
		return err
	}
	if r.CanRequest == nil && r.AutoApprove == nil && r.Can4K == nil && r.MovieQuota == nil && r.MovieDays == nil &&
		r.ShowQuota == nil && r.ShowDays == nil {
		return mapErr(x.q.DeleteRequestRules(ctx, u))
	}
	r.UpdatedAt = db.Now()
	return mapErr(x.q.UpsertRequestRules(ctx, gen.UpsertRequestRulesParams{UserID: u, CanRequest: r.CanRequest,
		AutoApprove: r.AutoApprove, Can4k: r.Can4K, MovieQuota: i32(r.MovieQuota), MovieDays: i32(r.MovieDays),
		ShowQuota: i32(r.ShowQuota), ShowDays: i32(r.ShowDays), UpdatedAt: db.Millis(r.UpdatedAt)}))
}

func (x requestRepo) FindInLibrary(ctx context.Context, kind domain.ItemKind, provider, id string) ([]domain.LibraryMatch, error) {
	rows, err := x.q.ItemsByExternalID(ctx, gen.ItemsByExternalIDParams{Provider: provider, ExternalID: id, Kind: string(kind)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.LibraryMatch, len(rows))
	for i, r := range rows {
		out[i] = domain.LibraryMatch{ItemID: r.ID.String(), LibraryID: r.LibraryID.String(), Available: r.Available,
			MaxHeight: int(r.MaxHeight)}
	}
	return out, nil
}

// ── issues ───────────────────────────────────────────────────────────────

type issueRepo repos

func (x issueRepo) Insert(ctx context.Context, i *domain.Issue) error {
	if i.ID == "" {
		i.ID = db.NewID()
	}
	id, err := mustID(i.ID)
	if err != nil {
		return err
	}
	item, err := mustID(i.ItemID)
	if err != nil {
		return err
	}
	by, err := optID(i.ReportedBy)
	if err != nil {
		return err
	}
	now := db.Now()
	i.CreatedAt, i.UpdatedAt = now, now
	if i.Status == "" {
		i.Status = domain.IssueOpen
	}
	return mapErr(x.q.InsertIssue(ctx, gen.InsertIssueParams{ID: id, ItemID: item, ReportedBy: by, Kind: i.Kind, Body: i.Body,
		Status: i.Status, CreatedAt: db.Millis(now), UpdatedAt: db.Millis(now)}))
}

func toIssue(x gen.Issue, reporter, itemTitle, itemKind, showTitle string, comments int64) *domain.Issue {
	return &domain.Issue{ID: x.ID.String(), ItemID: x.ItemID.String(), ReportedBy: idStr(x.ReportedBy), Kind: x.Kind,
		Body: x.Body, Status: x.Status, ResolvedBy: idStr(x.ResolvedBy), CreatedAt: db.FromMillis(x.CreatedAt),
		UpdatedAt: db.FromMillis(x.UpdatedAt), ResolvedAt: tptr(x.ResolvedAt), ReporterName: reporter,
		ItemTitle: itemTitle, ItemKind: domain.ItemKind(itemKind), ShowTitle: showTitle, Comments: int(comments)}
}

func (x issueRepo) Get(ctx context.Context, id string) (*domain.Issue, error) {
	u, err := mustID(id)
	if err != nil {
		return nil, err
	}
	r, err := x.q.GetIssue(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	return toIssue(gen.Issue{ID: r.ID, ItemID: r.ItemID, ReportedBy: r.ReportedBy, Kind: r.Kind, Body: r.Body, Status: r.Status,
		ResolvedBy: r.ResolvedBy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, ResolvedAt: r.ResolvedAt},
		r.ReporterName, r.ItemTitle, r.ItemKind, r.ShowTitle, r.CommentCount), nil
}

func (x issueRepo) List(ctx context.Context, f domain.IssueFilter) ([]*domain.Issue, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	rows, err := x.q.ListIssues(ctx, gen.ListIssuesParams{Status: f.Status, UserFilter: f.UserID, ItemFilter: f.ItemID,
		RowLimit: int32(f.Limit), RowOffset: int32(f.Offset)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Issue, len(rows))
	for i, r := range rows {
		out[i] = toIssue(gen.Issue{ID: r.ID, ItemID: r.ItemID, ReportedBy: r.ReportedBy, Kind: r.Kind, Body: r.Body,
			Status: r.Status, ResolvedBy: r.ResolvedBy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, ResolvedAt: r.ResolvedAt},
			r.ReporterName, r.ItemTitle, r.ItemKind, r.ShowTitle, r.CommentCount)
	}
	return out, nil
}

func (x issueRepo) SetStatus(ctx context.Context, id, status, by string, at *time.Time) error {
	u, err := mustID(id)
	if err != nil {
		return err
	}
	b, err := optID(by)
	if err != nil {
		return err
	}
	n, err := x.q.SetIssueStatus(ctx, gen.SetIssueStatusParams{Status: status, ResolvedBy: b, ResolvedAt: optMs(at),
		UpdatedAt: db.Millis(db.Now()), ID: u})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x issueRepo) Touch(ctx context.Context, id string, at time.Time) error {
	u, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.TouchIssue(ctx, gen.TouchIssueParams{UpdatedAt: db.Millis(at), ID: u}))
}

func (x issueRepo) Delete(ctx context.Context, id string) error {
	u, err := mustID(id)
	if err != nil {
		return err
	}
	n, err := x.q.DeleteIssue(ctx, u)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x issueRepo) AddComment(ctx context.Context, c *domain.IssueComment) error {
	if c.ID == "" {
		c.ID = db.NewID()
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = db.Now()
	}
	id, err := mustID(c.ID)
	if err != nil {
		return err
	}
	issue, err := mustID(c.IssueID)
	if err != nil {
		return err
	}
	user, err := optID(c.UserID)
	if err != nil {
		return err
	}
	return mapErr(x.q.InsertIssueComment(ctx, gen.InsertIssueCommentParams{ID: id, IssueID: issue, UserID: user, Body: c.Body,
		CreatedAt: db.Millis(c.CreatedAt)}))
}

func (x issueRepo) Comments(ctx context.Context, issueID string) ([]*domain.IssueComment, error) {
	u, err := mustID(issueID)
	if err != nil {
		return nil, err
	}
	rows, err := x.q.ListIssueComments(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.IssueComment, len(rows))
	for i, c := range rows {
		out[i] = &domain.IssueComment{ID: c.ID.String(), IssueID: c.IssueID.String(), UserID: idStr(c.UserID),
			UserName: c.UserName, Body: c.Body, CreatedAt: db.FromMillis(c.CreatedAt)}
	}
	return out, nil
}

// ── ratings ──────────────────────────────────────────────────────────────

func (x metadataRepo) SetRatings(ctx context.Context, itemID string, ratings []domain.Rating) error {
	u, err := mustID(itemID)
	if err != nil {
		return err
	}
	if err := x.q.DeleteItemRatings(ctx, u); err != nil {
		return mapErr(err)
	}
	now := db.Millis(db.Now())
	for _, r := range ratings {
		if err := x.q.InsertItemRating(ctx, gen.InsertItemRatingParams{ItemID: u, Source: r.Source, Value: r.Value,
			Votes: i32(r.Votes), UpdatedAt: now}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) Ratings(ctx context.Context, itemID string) ([]domain.Rating, error) {
	u, err := mustID(itemID)
	if err != nil {
		return nil, err
	}
	rows, err := x.q.ListItemRatings(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.Rating, len(rows))
	for i, r := range rows {
		out[i] = domain.Rating{Source: r.Source, Value: r.Value, Votes: fromI32(r.Votes)}
	}
	return out, nil
}
