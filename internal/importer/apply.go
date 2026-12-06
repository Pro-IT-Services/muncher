package importer

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// batchSize is how many titles one transaction writes.
const batchSize = 200

// merge brings a source record into a person's watch state. Muncher's data is
// never lowered or overwritten by older data: played stays played, the play
// count is the larger, the last play the later; a resume position is taken
// only when Muncher has none for the title or the source played it later;
// favourites are added, never removed. Shows keep only favourites (their
// watched state comes from their episodes); songs have no resume position.
func merge(cur domain.UserItemData, src State, kind domain.ItemKind) (domain.UserItemData, AppliedCount) {
	var c AppliedCount
	out := cur
	if kind != domain.ItemShow {
		if src.Played && !cur.Played {
			out.Played = true
			c.Played = 1
		}
		if src.PlayCount > cur.PlayCount {
			out.PlayCount = src.PlayCount
			c.PlayCounts = 1
		}
		later := src.LastPlayed != nil && (cur.LastPlayedAt == nil || src.LastPlayed.After(*cur.LastPlayedAt))
		if kind != domain.ItemTrack {
			none := cur.PositionMs == 0 && cur.LastPlayedAt == nil
			switch {
			case src.PositionMs > 0 && (none || later) && src.PositionMs != cur.PositionMs:
				out.PositionMs = src.PositionMs
				c.Positions = 1
			case later && src.PositionMs == 0 && src.Played && cur.PositionMs > 0:
				// Finished on the source after it was left part-way here.
				out.PositionMs = 0
				c.Positions = 1
			}
		}
		if later {
			t := *src.LastPlayed
			out.LastPlayedAt = &t
		}
	}
	if src.Favorite && !cur.Favorite {
		out.Favorite = true
		c.Favorites = 1
	}
	return out, c
}

func changed(a, b domain.UserItemData) bool {
	if a.Played != b.Played || a.PlayCount != b.PlayCount || a.PositionMs != b.PositionMs || a.Favorite != b.Favorite {
		return true
	}
	if (a.LastPlayedAt == nil) != (b.LastPlayedAt == nil) {
		return true
	}
	return a.LastPlayedAt != nil && !a.LastPlayedAt.Equal(*b.LastPlayedAt)
}

// combine folds two source records of one catalogue title (the same film in
// two source libraries) into one, the same way merge does.
func combine(a, b State) State {
	out := a
	out.Played = a.Played || b.Played
	out.PlayCount = max(a.PlayCount, b.PlayCount)
	out.Favorite = a.Favorite || b.Favorite
	if b.LastPlayed != nil && (a.LastPlayed == nil || b.LastPlayed.After(*a.LastPlayed)) {
		out.LastPlayed, out.PositionMs = b.LastPlayed, b.PositionMs
	} else if a.LastPlayed == nil && b.LastPlayed == nil && b.PositionMs > a.PositionMs {
		out.PositionMs = b.PositionMs
	}
	if out.Rating == 0 {
		out.Rating = b.Rating
	}
	return out
}

// applyUser writes one source person's records into one account.
func (s *Service) applyUser(ctx context.Context, snap *Snapshot, m *Matcher, sourceUserID, userID string) (*AppliedCount, error) {
	total := &AppliedCount{}
	byItem := map[string]State{}
	for _, st := range snap.States[sourceUserID] {
		it := snap.Items[st.ItemID]
		if it == nil {
			continue
		}
		id := m.Match(it, snap.Items).ItemID
		if id == "" {
			continue
		}
		if prev, ok := byItem[id]; ok {
			st = combine(prev, st)
		}
		st.ItemID = id
		byItem[id] = st
	}
	ids := make([]string, 0, len(byItem))
	for id := range byItem {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for start := 0; start < len(ids); start += batchSize {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch := ids[start:min(start+batchSize, len(ids))]
		var c AppliedCount
		err := s.Store.InTx(ctx, func(tx db.Repos) error {
			c = AppliedCount{}
			now := s.clock()
			for _, id := range batch {
				st := byItem[id]
				ok, err := tx.Items().Visible(ctx, userID, id)
				if err != nil {
					return err
				}
				if !ok {
					c.NotVisible++
					continue
				}
				kind := m.Kind(id)
				if rt := m.Runtime(id); rt > 0 && st.PositionMs > rt {
					st.PositionMs = 0 // past the end of the title here: not a place to resume
				}
				d, wrote, err := writeMerged(ctx, tx, userID, id, st, kind, now)
				if err != nil {
					return err
				}
				if wrote {
					c.Played += d.Played
					c.PlayCounts += d.PlayCounts
					c.Positions += d.Positions
					c.Favorites += d.Favorites
				}
				if st.Rating != 0 && ratable(kind) {
					// Only where the person has none, in the write itself.
					added, err := tx.Imports().AddRating(ctx, userID, id, st.Rating, now)
					if err != nil {
						return err
					}
					if added {
						c.Ratings++
						wrote = true
					}
				}
				if !wrote {
					c.Unchanged++
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		total.add(c)
	}
	if err := s.applyPlaylists(ctx, snap, m, sourceUserID, userID, total); err != nil {
		return nil, err
	}
	return total, nil
}

// mergeTries is how often a title's watch state is read and merged again
// when it changed between reading and writing (a player saving a place).
const mergeTries = 5

// writeMerged merges a source record into the person's watch state of one
// title and writes it if it changed. The write only lands on the row as it
// was read; if something else wrote in between, it reads and merges again,
// so a newer place saved meanwhile is never lowered.
func writeMerged(ctx context.Context, tx db.Repos, userID, itemID string, st State, kind domain.ItemKind, now time.Time) (AppliedCount, bool, error) {
	for range mergeTries {
		cur, err := tx.UserData().Get(ctx, userID, itemID)
		seen := cur
		if errors.Is(err, db.ErrNotFound) {
			cur, seen = &domain.UserItemData{UserID: userID, ItemID: itemID}, nil
		} else if err != nil {
			return AppliedCount{}, false, err
		}
		next, d := merge(*cur, st, kind)
		if !changed(*cur, next) {
			return d, false, nil
		}
		next.UpdatedAt = now
		ok, err := tx.Imports().WriteUserData(ctx, &next, seen)
		if err != nil {
			return AppliedCount{}, false, err
		}
		if ok {
			return d, true, nil
		}
	}
	return AppliedCount{}, false, errors.New("a title's watch state kept changing while it was imported; try again")
}

func (c *AppliedCount) add(o AppliedCount) {
	c.Played += o.Played
	c.PlayCounts += o.PlayCounts
	c.Positions += o.Positions
	c.Favorites += o.Favorites
	c.Ratings += o.Ratings
	c.Unchanged += o.Unchanged
	c.NotVisible += o.NotVisible
	c.PlaylistsCreated += o.PlaylistsCreated
	c.PlaylistsUpdated += o.PlaylistsUpdated
	c.EntriesAdded += o.EntriesAdded
	c.EntriesSkipped += o.EntriesSkipped
	c.PlaylistsSkipped += o.PlaylistsSkipped
}

// applyPlaylists makes the person's source playlists in Muncher. Playlists
// hold songs: other entries, and entries not matched or not visible to the
// person, are skipped and counted. A playlist an earlier run made from the
// same source playlist gets the songs it lacks instead of a second playlist.
func (s *Service) applyPlaylists(ctx context.Context, snap *Snapshot, m *Matcher, sourceUserID, userID string, total *AppliedCount) error {
	for _, pl := range snap.Playlists[sourceUserID] {
		if err := ctx.Err(); err != nil {
			return err
		}
		var c AppliedCount
		err := s.Store.InTx(ctx, func(tx db.Repos) error {
			c = AppliedCount{}
			var songs []string
			seen := map[string]bool{}
			for _, sid := range pl.Items {
				it := snap.Items[sid]
				id := ""
				if it != nil {
					id = m.Match(it, snap.Items).ItemID
				}
				if id == "" || m.Kind(id) != domain.ItemTrack {
					c.EntriesSkipped++
					continue
				}
				ok, err := tx.Items().Visible(ctx, userID, id)
				if err != nil {
					return err
				}
				if !ok {
					c.EntriesSkipped++
					continue
				}
				if seen[id] {
					continue
				}
				seen[id] = true
				songs = append(songs, id)
			}
			now := s.clock()
			var target *domain.Playlist
			if plID, err := tx.Imports().Link(ctx, snap.SourceKey, pl.ID, userID); err == nil {
				if p, err := tx.Playlists().Get(ctx, plID); err == nil && p.UserID == userID && p.Rules == nil {
					target = p
				}
			} else if !errors.Is(err, db.ErrNotFound) {
				return err
			}
			if target != nil {
				entries, err := tx.Playlists().Entries(ctx, target.ID)
				if err != nil {
					return err
				}
				have := map[string]bool{}
				for _, e := range entries {
					have[e.ItemID] = true
				}
				var add []string
				for _, id := range songs {
					if !have[id] {
						add = append(add, id)
					}
				}
				room := domain.MaxPlaylistEntries - len(entries)
				if len(add) > room {
					c.EntriesSkipped += len(add) - max(room, 0)
					add = add[:max(room, 0)]
				}
				if len(add) > 0 {
					if _, err := tx.Playlists().AddEntries(ctx, target.ID, add, now); err != nil {
						return err
					}
					c.PlaylistsUpdated++
					c.EntriesAdded += len(add)
				}
				return nil
			}
			if len(songs) == 0 {
				c.PlaylistsSkipped++
				return nil
			}
			mine, err := tx.Playlists().ListByUser(ctx, userID)
			if err != nil {
				return err
			}
			if len(mine) >= domain.MaxPlaylists {
				c.PlaylistsSkipped++
				c.EntriesSkipped += len(songs)
				return nil
			}
			if len(songs) > domain.MaxPlaylistEntries {
				c.EntriesSkipped += len(songs) - domain.MaxPlaylistEntries
				songs = songs[:domain.MaxPlaylistEntries]
			}
			p := &domain.Playlist{UserID: userID, Name: freeName(pl.Name, mine), CreatedAt: now}
			if err := tx.Playlists().Insert(ctx, p); err != nil {
				return err
			}
			if _, err := tx.Playlists().AddEntries(ctx, p.ID, songs, now); err != nil {
				return err
			}
			c.PlaylistsCreated++
			c.EntriesAdded += len(songs)
			return tx.Imports().SetLink(ctx, &domain.ImportLink{SourceKey: snap.SourceKey, SourcePlaylist: pl.ID,
				UserID: userID, PlaylistID: p.ID, UpdatedAt: now})
		})
		if err != nil {
			return fmt.Errorf("playlist: %w", err)
		}
		total.add(c)
	}
	return nil
}

// freeName is name, or name with a number when the person has a playlist
// of that name already.
func freeName(name string, mine []*domain.Playlist) string {
	if name == "" {
		name = "Imported playlist"
	}
	taken := map[string]bool{}
	for _, p := range mine {
		taken[p.Name] = true
	}
	if !taken[name] {
		return name
	}
	for i := 2; ; i++ {
		suffix := " (" + strconv.Itoa(i) + ")"
		base := []rune(name)
		if len(base)+len([]rune(suffix)) > maxText {
			base = base[:maxText-len([]rune(suffix))]
		}
		if n := string(base) + suffix; !taken[n] {
			return n
		}
	}
}

func (s *Service) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return db.Now()
}
