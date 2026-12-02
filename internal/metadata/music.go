package metadata

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library/naming"
)

// Music metadata. File tags were read by the scan; a refresh adds artwork
// (folder pictures, then art inside the files, then the Cover Art Archive
// and fanart.tv) and, unless switched off, MusicBrainz ids, genres and
// release dates. Tags and an admin's edits win over MusicBrainz.

// musicBrainz returns the shared client.
func (r *Refresher) musicBrainz() *MusicBrainz {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.mb == nil {
		r.mb = NewMusicBrainz(r.Cache)
	}
	return r.mb
}

// trackFiles lists the present files of an album's tracks, in track order.
func (r *Refresher) trackFiles(ctx context.Context, albumID string) ([]*domain.MediaFile, error) {
	tracks, err := r.Store.Metadata().Children(ctx, albumID)
	if err != nil {
		return nil, err
	}
	var out []*domain.MediaFile
	for _, t := range tracks {
		versions, err := r.Store.Media().ListVersions(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		for _, v := range versions {
			files, err := r.Store.Media().ListFilesByVersion(ctx, v.ID)
			if err != nil {
				return nil, err
			}
			for _, f := range files {
				if f.MissingSince == nil {
					out = append(out, f)
				}
			}
		}
	}
	return out, nil
}

// albumDirs are the folders an album's cover may be in: the folder of its
// first file and, when that is a "CD1" folder, the one above.
func albumDirs(files []*domain.MediaFile) []string {
	if len(files) == 0 {
		return nil
	}
	dir := filepath.Dir(files[0].Path)
	dirs := []string{dir}
	if base := strings.ToLower(filepath.Base(dir)); strings.HasPrefix(base, "cd") || strings.HasPrefix(base, "disc") || strings.HasPrefix(base, "disk") {
		dirs = append(dirs, filepath.Dir(dir))
	}
	return dirs
}

// embeddedCover finds a picture inside an album's files.
func (r *Refresher) embeddedCover(ctx context.Context, files []*domain.MediaFile) []ImageMeta {
	for _, f := range files {
		streams, err := r.Store.Media().ListStreams(ctx, f.ID)
		if err != nil {
			continue
		}
		for _, s := range streams {
			if s.Kind == "attachment" && (s.Codec == "mjpeg" || s.Codec == "png" || s.Codec == "jpeg") {
				return []ImageMeta{{Kind: domain.ImagePoster, URL: EmbeddedURL(f.ID), Provider: domain.ProviderEmbedded}}
			}
		}
	}
	return nil
}

// EmbeddedURL stands for the picture inside a media file; the image cache
// takes it out of the file when it is first shown.
func EmbeddedURL(fileID string) string { return "embedded:" + fileID }

// EmbeddedFileID reads the file id back ("" for other URLs).
func EmbeddedFileID(u string) string {
	id, ok := strings.CutPrefix(u, "embedded:")
	if !ok {
		return ""
	}
	return id
}

func (r *Refresher) refreshAlbum(ctx context.Context, album *domain.Item, opt Options) error {
	files, err := r.trackFiles(ctx, album.ID)
	if err != nil {
		return err
	}
	local := AlbumArtwork(albumDirs(files)...)
	embedded := r.embeddedCover(ctx, files)
	ids, err := r.Store.Metadata().ExternalIDs(ctx, album.ID)
	if err != nil {
		return err
	}
	settings, err := LoadSettings(ctx, r.Store, r.Box)
	if err != nil {
		return err
	}
	artistName := ""
	if album.ParentID != "" {
		if a, err := r.Store.Items().Get(ctx, album.ParentID); err == nil {
			artistName = a.Title
		}
	}

	var remote []ImageMeta
	var mb *MusicAlbum
	fetched := false
	if !settings.MusicBrainzOff && !opt.Unmatch {
		mb, err = r.lookUpAlbum(ctx, album, ids, artistName)
		switch {
		case errors.Is(err, context.Canceled):
			return err
		case err != nil:
			r.Log.Warn("musicbrainz album lookup", "album", album.Title, "err", err)
		default:
			fetched = true
		}
		if mb != nil {
			ids[domain.ProviderMusicBrainzGroup] = mb.GroupID
			if mb.ArtistID != "" && ids[domain.ProviderMusicBrainzAlbumArt] == "" {
				ids[domain.ProviderMusicBrainzAlbumArt] = mb.ArtistID
			}
			if has, err := r.musicBrainz().HasCover(ctx, mb.GroupID); err == nil && has {
				remote = append(remote, ImageMeta{Kind: domain.ImagePoster, URL: r.musicBrainz().CoverURL(mb.GroupID), Provider: domain.ProviderCoverArt})
			} else if err != nil {
				fetched = false // keep the cover found before
				r.Log.Warn("cover art lookup", "album", album.Title, "err", err)
			}
		}
	}
	if opt.Unmatch {
		for _, k := range []string{domain.ProviderMusicBrainzGroup, domain.ProviderMusicBrainzAlbumArt} {
			delete(ids, k)
		}
		fetched = true
	}

	now := db.Now()
	locked := lockedSet(album.LockedFields)
	if mb != nil {
		if y := yearOf(mb.Date); y > 0 && album.Year == nil && !locked[domain.FieldYear] {
			album.Year = &y
		}
		if len(mb.Date) == 10 && album.PremiereDate == "" && !locked[domain.FieldPremiereDate] {
			album.PremiereDate = mb.Date
		}
	}
	album.MatchState = domain.MatchUnmatched
	if ids[domain.ProviderMusicBrainzGroup] != "" {
		album.MatchState = domain.MatchMatched
	}
	album.SearchText = naming.SearchText(album.Title, artistName)
	album.MetadataRefreshedAt, album.UpdatedAt = &now, now
	return r.Store.InTx(ctx, func(tx db.Repos) error {
		md := tx.Metadata()
		if err := md.UpdateItem(ctx, album); err != nil {
			return err
		}
		if err := md.SetExternalIDs(ctx, album.ID, ids); err != nil {
			return err
		}
		if mb != nil && len(mb.Genres) > 0 && !locked[domain.FieldGenres] {
			// The files' own genres win; MusicBrainz fills in when they have none.
			tags, err := md.ItemTags(ctx, album.ID)
			if err != nil {
				return err
			}
			if !hasTag(tags, "genre") {
				if err := md.SetItemTags(ctx, album.ID, "genre", mb.Genres); err != nil {
					return err
				}
			}
		}
		return saveMusicImages(ctx, md, album.ID, local, embedded, remote, fetched)
	})
}

func (r *Refresher) lookUpAlbum(ctx context.Context, album *domain.Item, ids map[string]string, artist string) (*MusicAlbum, error) {
	mb := r.musicBrainz()
	group := ids[domain.ProviderMusicBrainzGroup]
	if group == "" && ids[domain.ProviderMusicBrainzAlbum] != "" {
		g, err := mb.ReleaseGroupOf(ctx, ids[domain.ProviderMusicBrainzAlbum])
		if err != nil {
			return nil, err
		}
		group = g
	}
	if group != "" {
		return mb.Album(ctx, group)
	}
	return mb.FindAlbum(ctx, album.Title, artist)
}

func (r *Refresher) refreshArtist(ctx context.Context, artist *domain.Item, opt Options) error {
	lib, err := r.Store.Libraries().Get(ctx, artist.LibraryID)
	if err != nil {
		return err
	}
	albums, err := r.Store.Metadata().Children(ctx, artist.ID)
	if err != nil {
		return err
	}
	// The artist's folder holds their albums' folders, under the library root.
	artistDir := ""
	for _, a := range albums {
		files, err := r.trackFiles(ctx, a.ID)
		if err != nil || len(files) == 0 {
			continue
		}
		dirs := albumDirs(files)
		parent := filepath.Dir(dirs[len(dirs)-1])
		if root := rootOf(lib.Paths, parent+string(filepath.Separator)+"x"); root != "" && filepath.Clean(root) != filepath.Clean(parent) {
			artistDir = parent
		}
		break
	}
	local := ArtistArtwork(artistDir)
	ids, err := r.Store.Metadata().ExternalIDs(ctx, artist.ID)
	if err != nil {
		return err
	}
	settings, err := LoadSettings(ctx, r.Store, r.Box)
	if err != nil {
		return err
	}
	var remote []ImageMeta
	var mb *MusicArtist
	fetched := false
	if !settings.MusicBrainzOff && !opt.Unmatch && artist.Title != "Various Artists" {
		id := ids[domain.ProviderMusicBrainz]
		if id == "" {
			// An album matched earlier may know its artist.
			for _, a := range albums {
				if aids, err := r.Store.Metadata().ExternalIDs(ctx, a.ID); err == nil && aids[domain.ProviderMusicBrainzAlbumArt] != "" {
					id = aids[domain.ProviderMusicBrainzAlbumArt]
					break
				}
			}
		}
		if id == "" {
			id, err = r.musicBrainz().FindArtist(ctx, artist.Title)
		}
		if err == nil && id != "" {
			mb, err = r.musicBrainz().Artist(ctx, id)
		}
		switch {
		case errors.Is(err, context.Canceled):
			return err
		case err != nil:
			r.Log.Warn("musicbrainz artist lookup", "artist", artist.Title, "err", err)
		default:
			fetched = true
		}
		if mb != nil {
			ids[domain.ProviderMusicBrainz] = mb.ID
			if settings.FanartKey != "" {
				f := NewFanart(settings.FanartKey, r.Cache)
				imgs, err := f.ArtistImages(ctx, mb.ID)
				if err != nil {
					fetched = false
					r.Log.Warn("fanart.tv artist images", "artist", artist.Title, "err", err)
				}
				remote = append(remote, imgs...)
			}
		}
	}
	if opt.Unmatch {
		delete(ids, domain.ProviderMusicBrainz)
		fetched = true
	}
	now := db.Now()
	locked := lockedSet(artist.LockedFields)
	if mb != nil {
		if mb.SortName != "" && !locked[domain.FieldSortTitle] {
			artist.SortTitle = naming.SortTitle(sortNameOf(mb.SortName))
		}
		if mb.Begin != "" && artist.PremiereDate == "" && !locked[domain.FieldPremiereDate] && len(mb.Begin) == 10 {
			artist.PremiereDate = mb.Begin
		}
		if y := yearOf(mb.Begin); y > 0 && artist.Year == nil && !locked[domain.FieldYear] {
			artist.Year = &y
		}
	}
	artist.MatchState = domain.MatchUnmatched
	if ids[domain.ProviderMusicBrainz] != "" {
		artist.MatchState = domain.MatchMatched
	}
	artist.SearchText = naming.SearchText(artist.Title)
	artist.MetadataRefreshedAt, artist.UpdatedAt = &now, now
	return r.Store.InTx(ctx, func(tx db.Repos) error {
		md := tx.Metadata()
		if err := md.UpdateItem(ctx, artist); err != nil {
			return err
		}
		if err := md.SetExternalIDs(ctx, artist.ID, ids); err != nil {
			return err
		}
		if mb != nil && len(mb.Genres) > 0 && !locked[domain.FieldGenres] {
			if err := md.SetItemTags(ctx, artist.ID, "genre", mb.Genres); err != nil {
				return err
			}
		}
		return saveMusicImages(ctx, md, artist.ID, local, nil, remote, fetched)
	})
}

// sortNameOf turns MusicBrainz's "Beatles, The" back into a name the sort
// rules understand ("The Beatles" sorts under B either way).
func sortNameOf(s string) string {
	if a, b, ok := strings.Cut(s, ", "); ok && !strings.Contains(b, " ") && len(b) <= 3 {
		return b + " " + a
	}
	return s
}

func hasTag(tags []domain.Tag, kind string) bool {
	for _, t := range tags {
		if t.Kind == kind {
			return true
		}
	}
	return false
}

// musicProviders are the remote image sources of music items.
var musicProviders = []string{domain.ProviderEmbedded, domain.ProviderCoverArt, domain.ProviderFanart}

// saveMusicImages stores an album's or artist's pictures. One per kind is
// chosen: an admin's earlier pick, else a picture in the folder, else one
// inside the files, else the Cover Art Archive's or fanart.tv's. Without a
// fresh answer from the internet the pictures found before are kept.
func saveMusicImages(ctx context.Context, md db.MetadataRepo, itemID string, local, embedded, remote []ImageMeta, fetched bool) error {
	prev, err := md.ItemImages(ctx, itemID)
	if err != nil {
		return err
	}
	if !fetched {
		remote = nil
		for _, p := range prev {
			if p.Source == "remote" && (p.Provider == domain.ProviderCoverArt || p.Provider == domain.ProviderFanart) {
				remote = append(remote, ImageMeta{Kind: p.Kind, URL: p.URL, Language: p.Language, Provider: p.Provider})
			}
		}
	}
	remoteRows, localRows := imageSet(prev, append(append([]ImageMeta{}, embedded...), remote...), local, "")
	byProvider := map[string][]*domain.Image{}
	for _, row := range remoteRows {
		byProvider[row.Provider] = append(byProvider[row.Provider], row)
	}
	for _, p := range musicProviders {
		if err := md.ReplaceItemImages(ctx, itemID, p, byProvider[p]); err != nil {
			return err
		}
	}
	return md.ReplaceItemImages(ctx, itemID, domain.ProviderLocal, localRows)
}
