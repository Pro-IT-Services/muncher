package sqlite

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
	"muncher/internal/smartpl"
)

func (x repos) Playlists() db.PlaylistRepo  { return playlistRepo(x) }
func (s *Store) Playlists() db.PlaylistRepo { return s.rp().Playlists() }

type playlistRepo repos

func toPlaylist(id, user, name, rules string, created, updated, count, dur int64) *domain.Playlist {
	return &domain.Playlist{ID: id, UserID: user, Name: name, CreatedAt: db.FromMillis(created), UpdatedAt: db.FromMillis(updated),
		Count: count, DurationMs: dur, Rules: smartpl.DecodeLoose(rules)}
}

func (x playlistRepo) Insert(ctx context.Context, p *domain.Playlist) error {
	if p.ID == "" {
		p.ID = db.NewID()
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = db.Now()
	}
	p.UpdatedAt = p.CreatedAt
	rules, err := smartpl.Encode(p.Rules)
	if err != nil {
		return err
	}
	return mapErr(x.w.InsertPlaylist(ctx, gen.InsertPlaylistParams{ID: p.ID, UserID: p.UserID, Name: p.Name, Rules: rules,
		CreatedAt: db.Millis(p.CreatedAt), UpdatedAt: db.Millis(p.UpdatedAt)}))
}

func (x playlistRepo) SetRules(ctx context.Context, id string, rules domain.SmartRules, now time.Time) error {
	enc, err := smartpl.Encode(&rules)
	if err != nil {
		return err
	}
	n, err := x.w.SetPlaylistRules(ctx, gen.SetPlaylistRulesParams{Rules: enc, UpdatedAt: db.Millis(now), ID: id})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x playlistRepo) Get(ctx context.Context, id string) (*domain.Playlist, error) {
	r, err := x.r.GetPlaylist(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toPlaylist(r.ID, r.UserID, r.Name, r.Rules, r.CreatedAt, r.UpdatedAt, r.EntryCount, r.DurationMs), nil
}

func (x playlistRepo) ListByUser(ctx context.Context, userID string) ([]*domain.Playlist, error) {
	rows, err := x.r.ListUserPlaylists(ctx, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Playlist, len(rows))
	for i, r := range rows {
		out[i] = toPlaylist(r.ID, r.UserID, r.Name, r.Rules, r.CreatedAt, r.UpdatedAt, r.EntryCount, r.DurationMs)
	}
	return out, nil
}

func (x playlistRepo) Rename(ctx context.Context, id, name string, now time.Time) error {
	n, err := x.w.RenamePlaylist(ctx, gen.RenamePlaylistParams{Name: name, UpdatedAt: db.Millis(now), ID: id})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x playlistRepo) Delete(ctx context.Context, id string) error {
	n, err := x.w.DeletePlaylist(ctx, id)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x playlistRepo) Entries(ctx context.Context, playlistID string) ([]*domain.PlaylistEntry, error) {
	rows, err := x.r.ListPlaylistEntries(ctx, playlistID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.PlaylistEntry, len(rows))
	for i, e := range rows {
		out[i] = &domain.PlaylistEntry{ID: e.ID, PlaylistID: e.PlaylistID, ItemID: e.ItemID, Position: int(e.Position),
			AddedAt: db.FromMillis(e.AddedAt)}
	}
	return out, nil
}

func (x playlistRepo) CountEntries(ctx context.Context, playlistID string) (int64, error) {
	n, err := x.r.CountPlaylistEntries(ctx, playlistID)
	return n, mapErr(err)
}

func (x playlistRepo) AddEntries(ctx context.Context, playlistID string, itemIDs []string, now time.Time) ([]*domain.PlaylistEntry, error) {
	last, err := x.w.LastPlaylistPosition(ctx, playlistID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.PlaylistEntry, 0, len(itemIDs))
	for i, id := range itemIDs {
		e := &domain.PlaylistEntry{ID: db.NewID(), PlaylistID: playlistID, ItemID: id, Position: int(last) + 1 + i, AddedAt: now}
		if err := x.w.InsertPlaylistEntry(ctx, gen.InsertPlaylistEntryParams{ID: e.ID, PlaylistID: playlistID, ItemID: id,
			Position: int64(e.Position), AddedAt: db.Millis(now)}); err != nil {
			return nil, mapErr(err)
		}
		out = append(out, e)
	}
	return out, mapErr(x.w.TouchPlaylist(ctx, gen.TouchPlaylistParams{UpdatedAt: db.Millis(now), ID: playlistID}))
}

func (x playlistRepo) RemoveEntry(ctx context.Context, playlistID, entryID string, now time.Time) error {
	n, err := x.w.DeletePlaylistEntry(ctx, gen.DeletePlaylistEntryParams{ID: entryID, PlaylistID: playlistID})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return mapErr(x.w.TouchPlaylist(ctx, gen.TouchPlaylistParams{UpdatedAt: db.Millis(now), ID: playlistID}))
}

func (x playlistRepo) SetOrder(ctx context.Context, playlistID string, entryIDs []string, now time.Time) error {
	for i, id := range entryIDs {
		if err := x.w.SetPlaylistEntryPosition(ctx, gen.SetPlaylistEntryPositionParams{Position: int64(i), ID: id, PlaylistID: playlistID}); err != nil {
			return mapErr(err)
		}
	}
	return mapErr(x.w.TouchPlaylist(ctx, gen.TouchPlaylistParams{UpdatedAt: db.Millis(now), ID: playlistID}))
}
