package sqlite

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

// ── users: management and access ─────────────────────────────────────────

func (x userRepo) Update(ctx context.Context, u *domain.User) error {
	n, err := x.w.UpdateUser(ctx, gen.UpdateUserParams{
		DisplayName: u.DisplayName, Role: string(u.Role), IsDisabled: b2i(u.Disabled),
		MaxContentRating: nstr(u.MaxContentRating), MaxAge: nint(u.MaxAge), BlockUnrated: b2i(u.BlockUnrated),
		AllLibraries: b2i(u.AllLibraries), ID: u.ID,
	})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x userRepo) SetDisplayName(ctx context.Context, id, name string) error {
	return mapErr(x.w.SetUserDisplayName(ctx, gen.SetUserDisplayNameParams{DisplayName: name, ID: id}))
}

func (x userRepo) SetPrefs(ctx context.Context, id, prefs string) error {
	return mapErr(x.w.SetUserPrefs(ctx, gen.SetUserPrefsParams{Prefs: prefs, ID: id}))
}

func (x userRepo) Delete(ctx context.Context, id string) error {
	n, err := x.w.DeleteUser(ctx, id)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x userRepo) SetLibraries(ctx context.Context, userID string, ids []string) error {
	if err := x.w.DeleteUserLibraries(ctx, userID); err != nil {
		return mapErr(err)
	}
	for _, id := range ids {
		if err := x.w.InsertUserLibrary(ctx, gen.InsertUserLibraryParams{UserID: userID, LibraryID: id}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x userRepo) Libraries(ctx context.Context, userID string) ([]string, error) {
	ids, err := x.r.ListUserLibraries(ctx, userID)
	if ids == nil {
		ids = []string{}
	}
	return ids, mapErr(err)
}

func (x userRepo) LibraryVisible(ctx context.Context, userID, libraryID string) (bool, error) {
	n, err := x.r.LibraryVisible(ctx, gen.LibraryVisibleParams{UserID: userID, LibraryID: libraryID})
	return n > 0, mapErr(err)
}

func (x itemRepo) Visible(ctx context.Context, userID, itemID string) (bool, error) {
	n, err := x.r.ItemVisible(ctx, gen.ItemVisibleParams{ItemID: itemID, UserID: userID})
	return n > 0, mapErr(err)
}

func (x itemRepo) ViewersOf(ctx context.Context, itemID string) ([]string, error) {
	ids, err := x.r.UsersSeeingItem(ctx, itemID)
	return ids, mapErr(err)
}

func (x itemRepo) AddedSince(ctx context.Context, libraryID string, since time.Time) ([]*domain.NewItem, error) {
	rows, err := x.r.ListItemsAddedSince(ctx, gen.ListItemsAddedSinceParams{LibraryID: libraryID, Since: db.Millis(since)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.NewItem, len(rows))
	for i, r := range rows {
		out[i] = &domain.NewItem{ID: r.ID, Kind: domain.ItemKind(r.Kind), Title: r.Title, ShowID: r.ShowID.String,
			IndexNumber: intp(r.IndexNumber), ParentIndexNumber: intp(r.ParentIndexNumber)}
	}
	return out, nil
}

func (x tokenRepo) RevokeForUser(ctx context.Context, userID string, at time.Time) error {
	return mapErr(x.w.RevokeTokensForUser(ctx, gen.RevokeTokensForUserParams{RevokedAt: ms(at), UserID: userID}))
}

// ── content ages ─────────────────────────────────────────────────────────

func (x metadataRepo) ItemsMissingContentAge(ctx context.Context, after string, limit int) ([]*domain.Item, error) {
	rows, err := x.r.ListItemsMissingContentAge(ctx, gen.ListItemsMissingContentAgeParams{After: after, RowLimit: int64(limit)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Item, len(rows))
	for i, r := range rows {
		out[i] = &domain.Item{ID: r.ID, ContentRating: r.ContentRating}
	}
	return out, nil
}

func (x metadataRepo) SetContentAge(ctx context.Context, itemID string, age *int) error {
	return mapErr(x.w.SetItemContentAge(ctx, gen.SetItemContentAgeParams{ContentAge: nint(age), ID: itemID}))
}

// ── history ──────────────────────────────────────────────────────────────

func (x playbackRepo) PlaysByUser(ctx context.Context, userID string, limit int) ([]*domain.Play, error) {
	rows, err := x.r.ListPlaysByUser(ctx, gen.ListPlaysByUserParams{UserID: userID, RowLimit: int64(limit)})
	if err != nil {
		return nil, mapErr(err)
	}
	return toPlays(rows), nil
}

func (x playbackRepo) PlaysSince(ctx context.Context, since time.Time) ([]*domain.Play, error) {
	rows, err := x.r.ListPlaysSince(ctx, db.Millis(since))
	if err != nil {
		return nil, mapErr(err)
	}
	return toPlays(rows), nil
}

func toPlays(rows []gen.PlayHistory) []*domain.Play {
	out := make([]*domain.Play, len(rows))
	for i, p := range rows {
		out[i] = &domain.Play{ID: p.ID, UserID: p.UserID, ItemID: p.ItemID, VersionID: p.VersionID.String,
			DeviceID: p.DeviceID.String, StartedAt: db.FromMillis(p.StartedAt), StoppedAt: tptr(p.StoppedAt),
			StartPositionMs: p.StartPositionMs, EndPositionMs: int64p(p.EndPositionMs), Method: p.Method,
			TranscodeReasons: p.TranscodeReasons, Backend: p.Backend, Client: p.Client, IP: p.Ip}
	}
	return out
}

// ── notifications ────────────────────────────────────────────────────────

func (x repos) Notifications() db.NotificationRepo  { return notificationRepo(x) }
func (s *Store) Notifications() db.NotificationRepo { return s.rp().Notifications() }

type notificationRepo repos

func (x notificationRepo) Add(ctx context.Context, n *domain.Notification) error {
	if n.ID == "" {
		n.ID = db.NewID()
	}
	if n.CreatedAt.IsZero() {
		n.CreatedAt = db.Now()
	}
	return mapErr(x.w.InsertNotification(ctx, gen.InsertNotificationParams{
		ID: n.ID, UserID: n.UserID, Kind: n.Kind, Title: n.Title, Body: n.Body, Link: n.Link, CreatedAt: db.Millis(n.CreatedAt),
	}))
}

func (x notificationRepo) List(ctx context.Context, userID string, limit int) ([]*domain.Notification, error) {
	rows, err := x.r.ListNotifications(ctx, gen.ListNotificationsParams{UserID: userID, RowLimit: int64(limit)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Notification, len(rows))
	for i, n := range rows {
		out[i] = &domain.Notification{ID: n.ID, UserID: n.UserID, Kind: n.Kind, Title: n.Title, Body: n.Body,
			Link: n.Link, CreatedAt: db.FromMillis(n.CreatedAt), ReadAt: tptr(n.ReadAt)}
	}
	return out, nil
}

func (x notificationRepo) Unread(ctx context.Context, userID string) (int64, error) {
	n, err := x.r.CountUnreadNotifications(ctx, userID)
	return n, mapErr(err)
}

func (x notificationRepo) MarkAllRead(ctx context.Context, userID string, at time.Time) error {
	return mapErr(x.w.MarkNotificationsRead(ctx, gen.MarkNotificationsReadParams{ReadAt: ms(at), UserID: userID}))
}

func (x notificationRepo) DeleteBefore(ctx context.Context, before time.Time) (int64, error) {
	n, err := x.w.DeleteOldNotifications(ctx, db.Millis(before))
	return n, mapErr(err)
}

func (x userRepo) SetLanguage(ctx context.Context, id, language string) error {
	return mapErr(x.w.SetUserLanguage(ctx, gen.SetUserLanguageParams{Language: language, ID: id}))
}

func (x userRepo) Languages(ctx context.Context) ([]string, error) {
	out, err := x.r.ListUserLanguages(ctx)
	if out == nil {
		out = []string{}
	}
	return out, mapErr(err)
}

func (x userRepo) SetMaxQuality(ctx context.Context, id, home, away string) error {
	return mapErr(x.w.SetUserMaxQuality(ctx, gen.SetUserMaxQualityParams{MaxQualityHome: home, MaxQualityAway: away, ID: id}))
}
