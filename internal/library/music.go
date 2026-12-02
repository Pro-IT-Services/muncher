package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library/naming"
	"muncher/internal/music"
	"muncher/internal/probe"
)

// Music libraries are filed by tags, so a new or changed audio file is
// probed before it is filed: artist → album → track. Folder and file names
// fill in what the tags leave out.

// musicTask is a new audio file (ex nil) or one whose content changed.
type musicTask struct {
	f     found
	ex    *domain.MediaFile
	hash  string
	probe *probe.Result
	err   error
}

// TrackExtra is what a track keeps in its extra JSON.
type TrackExtra struct {
	Artists []string `json:"artists,omitempty"`
}

// scanMusic probes and files audio files in batches, so that a large first
// scan shows progress and keeps little in memory.
func (s *Scanner) scanMusic(ctx context.Context, lib *domain.Library, tasks []musicTask, res *Result, progress func(float64)) error {
	const batch = 64
	done := 0
	for start := 0; start < len(tasks); start += batch {
		part := tasks[start:min(len(tasks), start+batch)]
		s.probeMusic(ctx, part)
		if err := ctx.Err(); err != nil {
			return err
		}
		for i := range part {
			if err := s.fileMusic(ctx, lib, &part[i], res); err != nil {
				return err
			}
			done++
			progress(float64(done) / float64(len(tasks)))
		}
	}
	return nil
}

func (s *Scanner) probeMusic(ctx context.Context, tasks []musicTask) {
	if s.Prober == nil {
		return
	}
	workers := max(1, s.ProbeWorkers)
	if s.ProbeWorkers <= 0 {
		workers = 2
	}
	ch := make(chan *musicTask)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range ch {
				t.probe, t.err = s.Prober.Probe(ctx, t.f.path)
			}
		}()
	}
	for i := range tasks {
		if ctx.Err() != nil {
			break
		}
		ch <- &tasks[i]
	}
	close(ch)
	wg.Wait()
}

// trackOf works out a file's track from its tags and path.
func trackOf(t *musicTask) music.Track {
	var tags music.Track
	if t.probe != nil {
		tags = music.FromTags(t.probe.Tags)
	}
	return music.Merge(tags, music.FromPath(t.f.rel))
}

// fileMusic files one probed audio file and stores what the probe found.
func (s *Scanner) fileMusic(ctx context.Context, lib *domain.Library, t *musicTask, res *Result) error {
	if t.err != nil {
		s.Log.Warn("probe failed", "path", t.f.path, "err", t.err)
	}
	tr := trackOf(t)
	if t.ex == nil {
		hash, err := ContentHash(t.f.path, t.f.size)
		if err != nil {
			s.Log.Warn("cannot read file", "path", t.f.path, "err", err)
			return nil
		}
		t.hash = hash
	}
	now := s.now()
	versionKey := strings.TrimSuffix(t.f.rel, path.Ext(t.f.rel))
	return s.Store.InTx(ctx, func(r db.Repos) error {
		track, err := ensureTrack(ctx, r, lib, tr, now)
		if err != nil {
			return err
		}
		v, err := ensureVersion(ctx, r, track.ID, identity{versionKey: versionKey}, now)
		if err != nil {
			return err
		}
		var file *domain.MediaFile
		switch {
		case t.ex != nil:
			file = t.ex
			if file.VersionID != v.ID { // retagged: the file now belongs to another track
				if err := relocate(ctx, r, file, t.f, v, 1, track.ID); err != nil {
					return err
				}
				file.VersionID = v.ID
			}
			res.Changed++
		default:
			old, err := r.Media().FindMissingByHash(ctx, lib.ID, t.hash, t.f.size)
			switch {
			case err == nil:
				if err := relocate(ctx, r, old, t.f, v, 1, track.ID); err != nil {
					return err
				}
				old.Path, old.VersionID, old.MissingSince = t.f.path, v.ID, nil
				file = old
				res.Moved++
			case errors.Is(err, db.ErrNotFound):
				file = &domain.MediaFile{
					ID: db.NewID(), VersionID: v.ID, LibraryID: lib.ID, PartIndex: 1, Path: t.f.path, Size: t.f.size,
					Mtime: t.f.mtime, ContentHash: t.hash, CreatedAt: now, UpdatedAt: now,
				}
				if err := r.Media().InsertFile(ctx, file); err != nil {
					return err
				}
				res.Added++
			default:
				return err
			}
		}
		switch {
		case t.probe != nil:
			file.ProbedAt = &now
			file.ProbeError, file.Probe, file.Container = "", t.probe.Raw, t.probe.Container
			file.DurationMs, file.Bitrate = t.probe.DurationMs, t.probe.Bitrate
			if err := r.Media().UpdateFileProbe(ctx, file); err != nil {
				return err
			}
			if err := r.Media().ReplaceStreams(ctx, file.ID, t.probe.Streams); err != nil {
				return err
			}
			if err := r.Media().ReplaceChapters(ctx, file.ID, t.probe.Chapters); err != nil {
				return err
			}
			res.Probed++
			return updateVersionFromFiles(ctx, r, v.ID, t.probe)
		case t.err != nil:
			file.ProbedAt = &now
			file.ProbeError, file.Probe = t.err.Error(), "{}"
			res.ProbeErrors++
			return r.Media().UpdateFileProbe(ctx, file)
		}
		return nil
	})
}

// ensureTrack finds or creates a track with its album and artist. Call
// inside a transaction.
func ensureTrack(ctx context.Context, r db.Repos, lib *domain.Library, tr music.Track, now time.Time) (*domain.Item, error) {
	get := func(key string) (*domain.Item, error) { return r.Items().GetByGroupKey(ctx, lib.ID, key) }
	insert := func(it *domain.Item, search ...string) (*domain.Item, error) {
		it.ID, it.LibraryID, it.AddedAt, it.UpdatedAt = db.NewID(), lib.ID, now, now
		if it.SortTitle == "" {
			it.SortTitle = naming.SortTitle(it.Title)
		}
		it.SearchText = naming.SearchText(append([]string{it.Title}, search...)...)
		return it, r.Items().Insert(ctx, it)
	}
	setIDs := func(itemID string, ids map[string]string) error {
		for k, v := range ids {
			if v == "" {
				delete(ids, k)
			}
		}
		if len(ids) == 0 {
			return nil
		}
		return r.Metadata().SetExternalIDs(ctx, itemID, ids)
	}

	artistName := tr.AlbumArtistName()
	artist, err := get("artist:" + music.Fold(artistName))
	if errors.Is(err, db.ErrNotFound) {
		if artist, err = insert(&domain.Item{Kind: domain.ItemArtist, GroupKey: "artist:" + music.Fold(artistName), Title: artistName}); err == nil {
			err = setIDs(artist.ID, map[string]string{domain.ProviderMusicBrainz: tr.AlbumArtistMBID()})
		}
	}
	if err != nil {
		return nil, err
	}

	albumName := tr.AlbumName()
	albumKey := "album:" + artist.ID + ":" + music.Fold(albumName)
	album, err := get(albumKey)
	if errors.Is(err, db.ErrNotFound) {
		album, err = insert(&domain.Item{Kind: domain.ItemAlbum, GroupKey: albumKey, ParentID: artist.ID, ShowID: artist.ID,
			Title: albumName, Year: intPtr(tr.Year), PremiereDate: tr.Date}, artistName)
		if err == nil {
			err = setIDs(album.ID, map[string]string{
				domain.ProviderMusicBrainzAlbum: tr.MBRelease, domain.ProviderMusicBrainzGroup: tr.MBReleaseGroup,
				domain.ProviderMusicBrainzAlbumArt: tr.AlbumArtistMBID(),
			})
		}
		if err == nil && len(tr.Genres) > 0 {
			err = r.Metadata().SetItemTags(ctx, album.ID, "genre", tr.Genres)
		}
	} else if err == nil && album.Year == nil && tr.Year > 0 {
		album.Year, album.PremiereDate, album.UpdatedAt = intPtr(tr.Year), tr.Date, now
		err = r.Items().UpdateNaming(ctx, album)
	}
	if err != nil {
		return nil, err
	}

	key := fmt.Sprintf("track:%s:%d:%d:%s", album.ID, tr.Disc, tr.Number, music.Fold(tr.Title))
	extra, _ := json.Marshal(TrackExtra{Artists: tr.Artists})
	track, err := get(key)
	if errors.Is(err, db.ErrNotFound) {
		track, err = insert(&domain.Item{Kind: domain.ItemTrack, GroupKey: key, ParentID: album.ID, ShowID: artist.ID,
			Title: tr.Title, IndexNumber: intPtr(tr.Number), ParentIndexNumber: intPtr(tr.Disc), Year: intPtr(tr.Year),
			PremiereDate: tr.Date, Extra: string(extra)}, tr.Artists...)
		if err == nil {
			err = setIDs(track.ID, map[string]string{domain.ProviderMusicBrainz: tr.MBRecording})
		}
		if err == nil && len(tr.Genres) > 0 {
			err = r.Metadata().SetItemTags(ctx, track.ID, "genre", tr.Genres)
		}
	} else if err == nil && track.Extra != string(extra) {
		track.Extra = string(extra)
		err = r.Items().SetExtra(ctx, track.ID, track.Extra, now)
	}
	return track, err
}

// TrackArtists reads a track's artists from its extra JSON.
func TrackArtists(it *domain.Item) []string {
	var x TrackExtra
	_ = json.Unmarshal([]byte(it.Extra), &x)
	return x.Artists
}
