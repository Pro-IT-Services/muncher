package sqlite

import (
	"context"
	"database/sql"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

func (x repos) Requests() db.RequestRepo  { return requestRepo(x) }
func (s *Store) Requests() db.RequestRepo { return s.rp().Requests() }
func (x repos) Issues() db.IssueRepo      { return issueRepo(x) }
func (s *Store) Issues() db.IssueRepo     { return s.rp().Issues() }

type requestRepo repos

func nbool(v *bool) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: b2i(*v), Valid: true}
}

func boolp(n sql.NullInt64) *bool {
	if !n.Valid {
		return nil
	}
	v := n.Int64 != 0
	return &v
}

// ── targets ──────────────────────────────────────────────────────────────

func toTarget(t gen.FulfilTarget) *domain.FulfilTarget {
	return &domain.FulfilTarget{ID: t.ID, Kind: t.Kind, Name: t.Name, BaseURL: t.BaseUrl, SecretEnc: t.SecretEnc,
		Is4K: t.Is4k != 0, IsDefault: t.IsDefault != 0, Enabled: t.Enabled != 0, Options: t.Options,
		CreatedAt: db.FromMillis(t.CreatedAt), UpdatedAt: db.FromMillis(t.UpdatedAt)}
}

func (x requestRepo) clearOtherDefaults(ctx context.Context, t *domain.FulfilTarget) error {
	if !t.IsDefault {
		return nil
	}
	return mapErr(x.w.ClearOtherDefaultTargets(ctx, gen.ClearOtherDefaultTargetsParams{Kind: t.Kind, Is4k: b2i(t.Is4K), ID: t.ID}))
}

func (x requestRepo) InsertTarget(ctx context.Context, t *domain.FulfilTarget) error {
	if t.ID == "" {
		t.ID = db.NewID()
	}
	now := db.Now()
	t.CreatedAt, t.UpdatedAt = now, now
	if t.Options == "" {
		t.Options = "{}"
	}
	if err := x.w.InsertTarget(ctx, gen.InsertTargetParams{ID: t.ID, Kind: t.Kind, Name: t.Name, BaseUrl: t.BaseURL,
		SecretEnc: t.SecretEnc, Is4k: b2i(t.Is4K), IsDefault: b2i(t.IsDefault), Enabled: b2i(t.Enabled), Options: t.Options,
		CreatedAt: db.Millis(now), UpdatedAt: db.Millis(now)}); err != nil {
		return mapErr(err)
	}
	return x.clearOtherDefaults(ctx, t)
}

func (x requestRepo) UpdateTarget(ctx context.Context, t *domain.FulfilTarget) error {
	t.UpdatedAt = db.Now()
	if t.Options == "" {
		t.Options = "{}"
	}
	n, err := x.w.UpdateTarget(ctx, gen.UpdateTargetParams{Name: t.Name, BaseUrl: t.BaseURL, SecretEnc: t.SecretEnc,
		Is4k: b2i(t.Is4K), IsDefault: b2i(t.IsDefault), Enabled: b2i(t.Enabled), Options: t.Options,
		UpdatedAt: db.Millis(t.UpdatedAt), ID: t.ID})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return x.clearOtherDefaults(ctx, t)
}

func (x requestRepo) DeleteTarget(ctx context.Context, id string) error {
	n, err := x.w.DeleteTarget(ctx, id)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x requestRepo) GetTarget(ctx context.Context, id string) (*domain.FulfilTarget, error) {
	t, err := x.r.GetTarget(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toTarget(t), nil
}

func (x requestRepo) Targets(ctx context.Context) ([]*domain.FulfilTarget, error) {
	rows, err := x.r.ListTargets(ctx)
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
	return &domain.Request{ID: r.ID, RequestedBy: r.RequestedBy.String, MediaType: r.MediaType, TmdbID: int(r.TmdbID),
		TvdbID: intp(r.TvdbID), ImdbID: r.ImdbID, Title: r.Title, Year: intp(r.Year), PosterPath: r.PosterPath,
		Is4K: r.Is4k != 0, Status: r.Status, Note: r.Note, DecidedBy: r.DecidedBy.String, DecidedAt: tptr(r.DecidedAt),
		DeclineReason: r.DeclineReason, TargetID: r.TargetID.String, TargetOptions: r.TargetOptions, ItemID: r.ItemID.String,
		CreatedAt: db.FromMillis(r.CreatedAt), UpdatedAt: db.FromMillis(r.UpdatedAt), AvailableAt: tptr(r.AvailableAt),
		RequesterName: requester, Seasons: []domain.RequestSeason{}}
}

func (x requestRepo) Insert(ctx context.Context, r *domain.Request) error {
	if r.ID == "" {
		r.ID = db.NewID()
	}
	now := db.Now()
	if r.CreatedAt.IsZero() {
		r.CreatedAt = now
	}
	r.UpdatedAt = r.CreatedAt
	if r.TargetOptions == "" {
		r.TargetOptions = "{}"
	}
	if err := x.w.InsertRequest(ctx, gen.InsertRequestParams{ID: r.ID, RequestedBy: nstr(r.RequestedBy), MediaType: r.MediaType,
		TmdbID: int64(r.TmdbID), TvdbID: nint(r.TvdbID), ImdbID: r.ImdbID, Title: r.Title, Year: nint(r.Year),
		PosterPath: r.PosterPath, Is4k: b2i(r.Is4K), Status: r.Status, Note: r.Note, DecidedBy: nstr(r.DecidedBy),
		DecidedAt: nms(r.DecidedAt), TargetID: nstr(r.TargetID), TargetOptions: r.TargetOptions, ItemID: nstr(r.ItemID),
		CreatedAt: db.Millis(r.CreatedAt), UpdatedAt: db.Millis(r.UpdatedAt)}); err != nil {
		return mapErr(err)
	}
	for _, s := range r.Seasons {
		if err := x.w.InsertRequestSeason(ctx, gen.InsertRequestSeasonParams{RequestID: r.ID, SeasonNumber: int64(s.Number),
			Status: s.Status}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x requestRepo) seasons(ctx context.Context, r *domain.Request) error {
	rows, err := x.r.ListRequestSeasons(ctx, r.ID)
	if err != nil {
		return mapErr(err)
	}
	for _, s := range rows {
		r.Seasons = append(r.Seasons, domain.RequestSeason{Number: int(s.SeasonNumber), Status: s.Status})
	}
	return nil
}

func (x requestRepo) Get(ctx context.Context, id string) (*domain.Request, error) {
	row, err := x.r.GetRequest(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	r := toRequest(gen.Request{ID: row.ID, RequestedBy: row.RequestedBy, MediaType: row.MediaType, TmdbID: row.TmdbID,
		TvdbID: row.TvdbID, ImdbID: row.ImdbID, Title: row.Title, Year: row.Year, PosterPath: row.PosterPath, Is4k: row.Is4k,
		Status: row.Status, Note: row.Note, DecidedBy: row.DecidedBy, DecidedAt: row.DecidedAt, DeclineReason: row.DeclineReason,
		TargetID: row.TargetID, TargetOptions: row.TargetOptions, ItemID: row.ItemID, CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt, AvailableAt: row.AvailableAt}, row.RequesterName)
	return r, x.seasons(ctx, r)
}

func (x requestRepo) List(ctx context.Context, f domain.RequestFilter) ([]*domain.Request, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	rows, err := x.r.ListRequests(ctx, gen.ListRequestsParams{UserFilter: f.UserID, Status: f.Status, MediaType: f.MediaType,
		TmdbID: int64(f.TmdbID), RowLimit: int64(f.Limit), RowOffset: int64(f.Offset)})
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
		if err := x.seasons(ctx, out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (x requestRepo) Count(ctx context.Context, f domain.RequestFilter) (int64, error) {
	n, err := x.r.CountRequests(ctx, gen.CountRequestsParams{UserFilter: f.UserID, Status: f.Status, MediaType: f.MediaType,
		TmdbID: int64(f.TmdbID)})
	return n, mapErr(err)
}

func (x requestRepo) SetStatus(ctx context.Context, id, status, itemID string, availableAt *time.Time) error {
	n, err := x.w.SetRequestStatus(ctx, gen.SetRequestStatusParams{Status: status, ItemID: nstr(itemID),
		AvailableAt: nms(availableAt), UpdatedAt: db.Millis(db.Now()), ID: id})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x requestRepo) Decide(ctx context.Context, r *domain.Request) error {
	r.UpdatedAt = db.Now()
	if r.TargetOptions == "" {
		r.TargetOptions = "{}"
	}
	n, err := x.w.DecideRequest(ctx, gen.DecideRequestParams{Status: r.Status, DecidedBy: nstr(r.DecidedBy),
		DecidedAt: nms(r.DecidedAt), DeclineReason: r.DeclineReason, TargetID: nstr(r.TargetID),
		TargetOptions: r.TargetOptions, Is4k: b2i(r.Is4K), UpdatedAt: db.Millis(r.UpdatedAt), ID: r.ID})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x requestRepo) SetExternalIDs(ctx context.Context, id string, tvdbID *int, imdbID string) error {
	return mapErr(x.w.SetRequestExternalIDs(ctx, gen.SetRequestExternalIDsParams{TvdbID: nint(tvdbID), ImdbID: imdbID, ID: id}))
}

func (x requestRepo) SetSeasonStatus(ctx context.Context, id string, season int, status string) error {
	return mapErr(x.w.SetRequestSeasonStatus(ctx, gen.SetRequestSeasonStatusParams{Status: status, RequestID: id,
		SeasonNumber: int64(season)}))
}

func (x requestRepo) Delete(ctx context.Context, id string) error {
	n, err := x.w.DeleteRequest(ctx, id)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x requestRepo) CountMoviesSince(ctx context.Context, userID string, since time.Time) (int64, error) {
	n, err := x.r.CountUserMovieRequestsSince(ctx, gen.CountUserMovieRequestsSinceParams{UserID: nstr(userID), Since: db.Millis(since)})
	return n, mapErr(err)
}

func (x requestRepo) CountSeasonsSince(ctx context.Context, userID string, since time.Time) (int64, error) {
	n, err := x.r.CountUserSeasonsSince(ctx, gen.CountUserSeasonsSinceParams{UserID: nstr(userID), Since: db.Millis(since)})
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
	return mapErr(x.w.InsertFulfilment(ctx, gen.InsertFulfilmentParams{ID: f.ID, RequestID: f.RequestID, TargetID: nstr(f.TargetID),
		TargetName: f.TargetName, ExternalRef: f.ExternalRef, State: f.State, Detail: f.Detail, LastError: f.LastError,
		CreatedAt: db.Millis(f.CreatedAt), LastCheckedAt: nms(f.LastCheckedAt)}))
}

func (x requestRepo) UpdateFulfilment(ctx context.Context, f *domain.Fulfilment) error {
	return mapErr(x.w.UpdateFulfilment(ctx, gen.UpdateFulfilmentParams{ExternalRef: f.ExternalRef, State: f.State,
		Detail: f.Detail, LastError: f.LastError, LastCheckedAt: nms(f.LastCheckedAt), ID: f.ID}))
}

func (x requestRepo) Fulfilments(ctx context.Context, requestID string) ([]*domain.Fulfilment, error) {
	rows, err := x.r.ListFulfilments(ctx, requestID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Fulfilment, len(rows))
	for i, f := range rows {
		out[i] = &domain.Fulfilment{ID: f.ID, RequestID: f.RequestID, TargetID: f.TargetID.String, TargetName: f.TargetName,
			ExternalRef: f.ExternalRef, State: f.State, Detail: f.Detail, LastError: f.LastError,
			CreatedAt: db.FromMillis(f.CreatedAt), LastCheckedAt: tptr(f.LastCheckedAt)}
	}
	return out, nil
}

// ── rules ────────────────────────────────────────────────────────────────

func (x requestRepo) Rules(ctx context.Context, userID string) (*domain.RequestRules, error) {
	r, err := x.r.GetRequestRules(ctx, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.RequestRules{UserID: r.UserID, CanRequest: boolp(r.CanRequest), AutoApprove: boolp(r.AutoApprove),
		Can4K: boolp(r.Can4k), MovieQuota: intp(r.MovieQuota), MovieDays: intp(r.MovieDays), ShowQuota: intp(r.ShowQuota),
		ShowDays: intp(r.ShowDays), UpdatedAt: db.FromMillis(r.UpdatedAt)}, nil
}

func (x requestRepo) SetRules(ctx context.Context, r *domain.RequestRules) error {
	if r.CanRequest == nil && r.AutoApprove == nil && r.Can4K == nil && r.MovieQuota == nil && r.MovieDays == nil &&
		r.ShowQuota == nil && r.ShowDays == nil {
		return mapErr(x.w.DeleteRequestRules(ctx, r.UserID))
	}
	r.UpdatedAt = db.Now()
	return mapErr(x.w.UpsertRequestRules(ctx, gen.UpsertRequestRulesParams{UserID: r.UserID, CanRequest: nbool(r.CanRequest),
		AutoApprove: nbool(r.AutoApprove), Can4k: nbool(r.Can4K), MovieQuota: nint(r.MovieQuota), MovieDays: nint(r.MovieDays),
		ShowQuota: nint(r.ShowQuota), ShowDays: nint(r.ShowDays), UpdatedAt: db.Millis(r.UpdatedAt)}))
}

func (x requestRepo) FindInLibrary(ctx context.Context, kind domain.ItemKind, provider, id string) ([]domain.LibraryMatch, error) {
	rows, err := x.r.ItemsByExternalID(ctx, gen.ItemsByExternalIDParams{Provider: provider, ExternalID: id, Kind: string(kind)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.LibraryMatch, len(rows))
	for i, r := range rows {
		out[i] = domain.LibraryMatch{ItemID: r.ID, LibraryID: r.LibraryID, Available: r.Available != 0, MaxHeight: int(r.MaxHeight)}
	}
	return out, nil
}

// ── issues ───────────────────────────────────────────────────────────────

type issueRepo repos

func (x issueRepo) Insert(ctx context.Context, i *domain.Issue) error {
	if i.ID == "" {
		i.ID = db.NewID()
	}
	now := db.Now()
	i.CreatedAt, i.UpdatedAt = now, now
	if i.Status == "" {
		i.Status = domain.IssueOpen
	}
	return mapErr(x.w.InsertIssue(ctx, gen.InsertIssueParams{ID: i.ID, ItemID: i.ItemID, ReportedBy: nstr(i.ReportedBy),
		Kind: i.Kind, Body: i.Body, Status: i.Status, CreatedAt: db.Millis(now), UpdatedAt: db.Millis(now)}))
}

func toIssue(x gen.Issue, reporter, itemTitle, itemKind, showTitle string, comments int64) *domain.Issue {
	return &domain.Issue{ID: x.ID, ItemID: x.ItemID, ReportedBy: x.ReportedBy.String, Kind: x.Kind, Body: x.Body,
		Status: x.Status, ResolvedBy: x.ResolvedBy.String, CreatedAt: db.FromMillis(x.CreatedAt),
		UpdatedAt: db.FromMillis(x.UpdatedAt), ResolvedAt: tptr(x.ResolvedAt), ReporterName: reporter,
		ItemTitle: itemTitle, ItemKind: domain.ItemKind(itemKind), ShowTitle: showTitle, Comments: int(comments)}
}

func (x issueRepo) Get(ctx context.Context, id string) (*domain.Issue, error) {
	r, err := x.r.GetIssue(ctx, id)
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
	rows, err := x.r.ListIssues(ctx, gen.ListIssuesParams{Status: f.Status, UserFilter: f.UserID, ItemFilter: f.ItemID,
		RowLimit: int64(f.Limit), RowOffset: int64(f.Offset)})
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
	n, err := x.w.SetIssueStatus(ctx, gen.SetIssueStatusParams{Status: status, ResolvedBy: nstr(by), ResolvedAt: nms(at),
		UpdatedAt: db.Millis(db.Now()), ID: id})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x issueRepo) Touch(ctx context.Context, id string, at time.Time) error {
	return mapErr(x.w.TouchIssue(ctx, gen.TouchIssueParams{UpdatedAt: db.Millis(at), ID: id}))
}

func (x issueRepo) Delete(ctx context.Context, id string) error {
	n, err := x.w.DeleteIssue(ctx, id)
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
	return mapErr(x.w.InsertIssueComment(ctx, gen.InsertIssueCommentParams{ID: c.ID, IssueID: c.IssueID,
		UserID: nstr(c.UserID), Body: c.Body, CreatedAt: db.Millis(c.CreatedAt)}))
}

func (x issueRepo) Comments(ctx context.Context, issueID string) ([]*domain.IssueComment, error) {
	rows, err := x.r.ListIssueComments(ctx, issueID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.IssueComment, len(rows))
	for i, c := range rows {
		out[i] = &domain.IssueComment{ID: c.ID, IssueID: c.IssueID, UserID: c.UserID.String, UserName: c.UserName,
			Body: c.Body, CreatedAt: db.FromMillis(c.CreatedAt)}
	}
	return out, nil
}

// ── ratings ──────────────────────────────────────────────────────────────

func (x metadataRepo) SetRatings(ctx context.Context, itemID string, ratings []domain.Rating) error {
	if err := x.w.DeleteItemRatings(ctx, itemID); err != nil {
		return mapErr(err)
	}
	now := db.Millis(db.Now())
	for _, r := range ratings {
		if err := x.w.InsertItemRating(ctx, gen.InsertItemRatingParams{ItemID: itemID, Source: r.Source, Value: r.Value,
			Votes: nint(r.Votes), UpdatedAt: now}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) Ratings(ctx context.Context, itemID string) ([]domain.Rating, error) {
	rows, err := x.r.ListItemRatings(ctx, itemID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.Rating, len(rows))
	for i, r := range rows {
		out[i] = domain.Rating{Source: r.Source, Value: r.Value, Votes: intp(r.Votes)}
	}
	return out, nil
}
