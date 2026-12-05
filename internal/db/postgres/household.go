package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

// ── users: management and access ─────────────────────────────────────────

func (x userRepo) Update(ctx context.Context, u *domain.User) error {
	id, ok := pid(u.ID)
	if !ok {
		return db.ErrNotFound
	}
	n, err := x.q.UpdateUser(ctx, gen.UpdateUserParams{
		DisplayName: u.DisplayName, Role: string(u.Role), IsDisabled: u.Disabled,
		MaxContentRating: optStr(u.MaxContentRating), MaxAge: i32(u.MaxAge), BlockUnrated: u.BlockUnrated,
		AllLibraries: u.AllLibraries, ID: id,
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
	uid, ok := pid(id)
	if !ok {
		return db.ErrNotFound
	}
	return mapErr(x.q.SetUserDisplayName(ctx, gen.SetUserDisplayNameParams{DisplayName: name, ID: uid}))
}

func (x userRepo) SetPrefs(ctx context.Context, id, prefs string) error {
	uid, ok := pid(id)
	if !ok {
		return db.ErrNotFound
	}
	return mapErr(x.q.SetUserPrefs(ctx, gen.SetUserPrefsParams{Prefs: prefs, ID: uid}))
}

func (x userRepo) Delete(ctx context.Context, id string) error {
	uid, ok := pid(id)
	if !ok {
		return db.ErrNotFound
	}
	n, err := x.q.DeleteUser(ctx, uid)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x userRepo) SetLibraries(ctx context.Context, userID string, ids []string) error {
	uid, ok := pid(userID)
	if !ok {
		return db.ErrNotFound
	}
	if err := x.q.DeleteUserLibraries(ctx, uid); err != nil {
		return mapErr(err)
	}
	for _, id := range ids {
		lid, err := mustID(id)
		if err != nil {
			return err
		}
		if err := x.q.InsertUserLibrary(ctx, gen.InsertUserLibraryParams{UserID: uid, LibraryID: lid}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x userRepo) Libraries(ctx context.Context, userID string) ([]string, error) {
	uid, ok := pid(userID)
	if !ok {
		return []string{}, nil
	}
	rows, err := x.q.ListUserLibraries(ctx, uid)
	if err != nil {
		return nil, mapErr(err)
	}
	return uuidStrings(rows), nil
}

func uuidStrings(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

func (x userRepo) LibraryVisible(ctx context.Context, userID, libraryID string) (bool, error) {
	uid, ok := pid(userID)
	lid, ok2 := pid(libraryID)
	if !ok || !ok2 {
		return false, nil
	}
	n, err := x.q.LibraryVisible(ctx, gen.LibraryVisibleParams{UserID: uid, LibraryID: lid})
	return n > 0, mapErr(err)
}

func (x itemRepo) Visible(ctx context.Context, userID, itemID string) (bool, error) {
	uid, ok := pid(userID)
	iid, ok2 := pid(itemID)
	if !ok || !ok2 {
		return false, nil
	}
	n, err := x.q.ItemVisible(ctx, gen.ItemVisibleParams{ItemID: iid, UserID: uid})
	return n > 0, mapErr(err)
}

func (x itemRepo) ViewersOf(ctx context.Context, itemID string) ([]string, error) {
	iid, ok := pid(itemID)
	if !ok {
		return []string{}, nil
	}
	rows, err := x.q.UsersSeeingItem(ctx, iid)
	if err != nil {
		return nil, mapErr(err)
	}
	return uuidStrings(rows), nil
}

func (x itemRepo) AddedSince(ctx context.Context, libraryID string, since time.Time) ([]*domain.NewItem, error) {
	lid, ok := pid(libraryID)
	if !ok {
		return nil, nil
	}
	rows, err := x.q.ListItemsAddedSince(ctx, gen.ListItemsAddedSinceParams{LibraryID: lid, Since: db.Millis(since)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.NewItem, len(rows))
	for i, r := range rows {
		out[i] = &domain.NewItem{ID: r.ID.String(), Kind: domain.ItemKind(r.Kind), Title: r.Title, ShowID: idStr(r.ShowID),
			IndexNumber: fromI32(r.IndexNumber), ParentIndexNumber: fromI32(r.ParentIndexNumber)}
	}
	return out, nil
}

func (x tokenRepo) RevokeForUser(ctx context.Context, userID string, at time.Time) error {
	uid, ok := pid(userID)
	if !ok {
		return nil
	}
	return mapErr(x.q.RevokeTokensForUser(ctx, gen.RevokeTokensForUserParams{RevokedAt: msPtr(at), UserID: uid}))
}

// ── content ages ─────────────────────────────────────────────────────────

func (x metadataRepo) ItemsMissingContentAge(ctx context.Context, after string, limit int) ([]*domain.Item, error) {
	a := uuid.Nil
	if after != "" {
		if id, ok := pid(after); ok {
			a = id
		}
	}
	rows, err := x.q.ListItemsMissingContentAge(ctx, gen.ListItemsMissingContentAgeParams{After: a, RowLimit: int32(limit)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Item, len(rows))
	for i, r := range rows {
		out[i] = &domain.Item{ID: r.ID.String(), ContentRating: r.ContentRating}
	}
	return out, nil
}

func (x metadataRepo) SetContentAge(ctx context.Context, itemID string, age *int) error {
	iid, ok := pid(itemID)
	if !ok {
		return db.ErrNotFound
	}
	return mapErr(x.q.SetItemContentAge(ctx, gen.SetItemContentAgeParams{ContentAge: i32(age), ID: iid}))
}

// ── history ──────────────────────────────────────────────────────────────

func (x playbackRepo) PlaysByUser(ctx context.Context, userID string, limit int) ([]*domain.Play, error) {
	uid, ok := pid(userID)
	if !ok {
		return []*domain.Play{}, nil
	}
	rows, err := x.q.ListPlaysByUser(ctx, gen.ListPlaysByUserParams{UserID: uid, RowLimit: int32(limit)})
	if err != nil {
		return nil, mapErr(err)
	}
	return toPlays(rows), nil
}

func (x playbackRepo) PlaysSince(ctx context.Context, since time.Time) ([]*domain.Play, error) {
	rows, err := x.q.ListPlaysSince(ctx, db.Millis(since))
	if err != nil {
		return nil, mapErr(err)
	}
	return toPlays(rows), nil
}

func toPlays(rows []gen.PlayHistory) []*domain.Play {
	out := make([]*domain.Play, len(rows))
	for i, p := range rows {
		out[i] = &domain.Play{ID: p.ID.String(), UserID: p.UserID.String(), ItemID: p.ItemID.String(),
			VersionID: idStr(p.VersionID), DeviceID: idStr(p.DeviceID), StartedAt: db.FromMillis(p.StartedAt),
			StoppedAt: tptr(p.StoppedAt), StartPositionMs: p.StartPositionMs, EndPositionMs: p.EndPositionMs,
			Method: p.Method, TranscodeReasons: p.TranscodeReasons, Backend: p.Backend, Client: p.Client, IP: p.Ip}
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
	id, err := mustID(n.ID)
	if err != nil {
		return err
	}
	uid, err := mustID(n.UserID)
	if err != nil {
		return err
	}
	return mapErr(x.q.InsertNotification(ctx, gen.InsertNotificationParams{
		ID: id, UserID: uid, Kind: n.Kind, Title: n.Title, Body: n.Body, Link: n.Link, CreatedAt: db.Millis(n.CreatedAt),
	}))
}

func (x notificationRepo) List(ctx context.Context, userID string, limit int) ([]*domain.Notification, error) {
	uid, ok := pid(userID)
	if !ok {
		return []*domain.Notification{}, nil
	}
	rows, err := x.q.ListNotifications(ctx, gen.ListNotificationsParams{UserID: uid, RowLimit: int32(limit)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Notification, len(rows))
	for i, n := range rows {
		out[i] = &domain.Notification{ID: n.ID.String(), UserID: n.UserID.String(), Kind: n.Kind, Title: n.Title,
			Body: n.Body, Link: n.Link, CreatedAt: db.FromMillis(n.CreatedAt), ReadAt: tptr(n.ReadAt)}
	}
	return out, nil
}

func (x notificationRepo) Unread(ctx context.Context, userID string) (int64, error) {
	uid, ok := pid(userID)
	if !ok {
		return 0, nil
	}
	n, err := x.q.CountUnreadNotifications(ctx, uid)
	return n, mapErr(err)
}

func (x notificationRepo) MarkAllRead(ctx context.Context, userID string, at time.Time) error {
	uid, ok := pid(userID)
	if !ok {
		return nil
	}
	return mapErr(x.q.MarkNotificationsRead(ctx, gen.MarkNotificationsReadParams{ReadAt: msPtr(at), UserID: uid}))
}

func (x notificationRepo) DeleteBefore(ctx context.Context, before time.Time) (int64, error) {
	n, err := x.q.DeleteOldNotifications(ctx, db.Millis(before))
	return n, mapErr(err)
}

func (x userRepo) SetLanguage(ctx context.Context, id, language string) error {
	uid, ok := pid(id)
	if !ok {
		return db.ErrNotFound
	}
	return mapErr(x.q.SetUserLanguage(ctx, gen.SetUserLanguageParams{Language: language, ID: uid}))
}

func (x userRepo) Languages(ctx context.Context) ([]string, error) {
	out, err := x.q.ListUserLanguages(ctx)
	if out == nil {
		out = []string{}
	}
	return out, mapErr(err)
}

func (x userRepo) SetMaxQuality(ctx context.Context, id, home, away string) error {
	uid, ok := pid(id)
	if !ok {
		return db.ErrNotFound
	}
	return mapErr(x.q.SetUserMaxQuality(ctx, gen.SetUserMaxQualityParams{MaxQualityHome: home, MaxQualityAway: away, ID: uid}))
}
