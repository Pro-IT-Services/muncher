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

	"muncher/internal/books"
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
	// versionID is set for audiobook parts, whose order is settled at the end.
	versionID string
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
	parts := map[string]bool{}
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
			if part[i].versionID != "" && books.Format(part[i].f.rel) == "" {
				parts[part[i].versionID] = true
			}
			done++
			progress(float64(done) / float64(len(tasks)))
		}
	}
	return s.renumberParts(ctx, parts)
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
				if books.Format(t.f.rel) != "" {
					continue // book files are read, not probed
				}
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
	if lib.Kind == domain.LibraryBooks {
		return s.fileBook(ctx, lib, t, res)
	}
	if t.err != nil {
		s.Log.Warn("probe failed", "path", t.f.path, "err", t.err)
	}
	tr := trackOf(t)
	if !s.hashNew(t) {
		return nil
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
		file, err := placeFile(ctx, r, lib, t, v, track.ID, now, res)
		if err != nil {
			return err
		}
		if err := storeProbe(ctx, r, t, file, v, now, res); err != nil {
			return err
		}
		if t.probe == nil {
			return nil
		}
		// Loudness and encoder padding come from the same tags.
		return r.Audio().Set(ctx, FileAudioOf(file.ID, t.probe.Tags, t.f.lyrics, now))
	})
}

// hashNew fingerprints a new file; false when it cannot be read.
func (s *Scanner) hashNew(t *musicTask) bool {
	if t.ex != nil {
		return true
	}
	hash, err := ContentHash(t.f.path, t.f.size)
	if err != nil {
		s.Log.Warn("cannot read file", "path", t.f.path, "err", err)
		return false
	}
	t.hash = hash
	return true
}

// placeFile puts a file under its version: a changed file moves there if
// it was filed elsewhere, a new one is recognised as a moved missing file
// or added.
func placeFile(ctx context.Context, r db.Repos, lib *domain.Library, t *musicTask, v *domain.Version, itemID string,
	now time.Time, res *Result) (*domain.MediaFile, error) {
	if t.ex != nil {
		file := t.ex
		if file.VersionID != v.ID { // retagged: the file now belongs to another item
			if err := relocate(ctx, r, file, t.f, v, 1, itemID); err != nil {
				return nil, err
			}
			file.VersionID = v.ID
		}
		res.Changed++
		return file, nil
	}
	old, err := r.Media().FindMissingByHash(ctx, lib.ID, t.hash, t.f.size)
	switch {
	case err == nil:
		if err := relocate(ctx, r, old, t.f, v, 1, itemID); err != nil {
			return nil, err
		}
		old.Path, old.VersionID, old.MissingSince = t.f.path, v.ID, nil
		res.Moved++
		return old, nil
	case errors.Is(err, db.ErrNotFound):
		file := &domain.MediaFile{
			ID: db.NewID(), VersionID: v.ID, LibraryID: lib.ID, PartIndex: 1, Path: t.f.path, Size: t.f.size,
			Mtime: t.f.mtime, ContentHash: t.hash, CreatedAt: now, UpdatedAt: now,
		}
		if err := r.Media().InsertFile(ctx, file); err != nil {
			return nil, err
		}
		res.Added++
		return file, nil
	}
	return nil, err
}

// storeProbe records what ffprobe found (or that it failed).
func storeProbe(ctx context.Context, r db.Repos, t *musicTask, file *domain.MediaFile, v *domain.Version, now time.Time, res *Result) error {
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

// FileAudioOf reads what an audio file's tags say about its sound
// (ReplayGain, encoder delay and padding). A file without such tags still
// gets a row of nothing, which marks it as read.
func FileAudioOf(fileID string, tags map[string]string, sidecar bool, now time.Time) *domain.FileAudio {
	g, gl := music.GainFromTags(tags), music.GaplessFromTags(tags)
	a := &domain.FileAudio{FileID: fileID, TrackGain: g.TrackGain, TrackPeak: g.TrackPeak, AlbumGain: g.AlbumGain,
		AlbumPeak: g.AlbumPeak, HasLyrics: music.EmbeddedLyrics(tags) != "", SidecarLyrics: sidecar, UpdatedAt: now}
	if gl.Samples > 0 {
		a.DelaySamples, a.PaddingSamples, a.Samples = &gl.DelaySamples, &gl.PaddingSamples, &gl.Samples
	}
	return a
}
