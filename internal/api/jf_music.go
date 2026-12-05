package api

// Music in the Jellyfin-compatible API, for Finamp, Symfonium and other
// music apps: artists, albums and songs as MusicArtist, MusicAlbum and
// Audio items, audio streams (as they are or converted), playlists and
// instant mixes.

import (
	"errors"
	"math/rand/v2"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library"
	"muncher/internal/library/naming"
	"muncher/internal/music"
	"muncher/internal/probe"
)

// playlistsViewID is the library view that holds a person's playlists.
var playlistsViewID = jfID(uuid.NewSHA1(genreSpace, []byte("muncher:playlists")).String())

// musicFields adds album and artist details to a music item's answer.
func (s *jfServer) musicFields(c *jfCtx, it *domain.Item, d *jfItemDto) {
	count := func(q domain.ItemQuery) *int {
		q.UserID, q.Limit = c.user.ID, 1
		_, n, err := s.Store.Items().Query(c.ctx, q)
		if err != nil {
			return nil
		}
		v := int(n)
		return &v
	}
	var artist *domain.Item
	if it.ShowID != "" {
		artist = c.item(s, it.ShowID)
	}
	if artist != nil {
		d.AlbumArtist = artist.Title
		d.AlbumArtists = []jfNameID{{artist.Title, jfID(artist.ID)}}
		if len(d.BackdropImageTags) == 0 {
			if ai := pickImages(c.images(s, artist.ID), artist.Kind); len(ai.backdrops) > 0 {
				d.ParentBackdropItemID, d.ParentBackdropImageTags = jfID(artist.ID), ai.backdrops
			}
		}
	}
	switch it.Kind {
	case domain.ItemArtist:
		d.AlbumCount = count(domain.ItemQuery{ParentID: it.ID, Kinds: []domain.ItemKind{domain.ItemAlbum}})
		d.ChildCount = d.AlbumCount
		d.SongCount = count(domain.ItemQuery{ParentID: it.ID, Recursive: true, Kinds: []domain.ItemKind{domain.ItemTrack}})
		d.RecursiveItemCount = d.SongCount
	case domain.ItemAlbum:
		if artist != nil {
			d.Artists, d.ArtistItems = []string{artist.Title}, d.AlbumArtists
		}
		d.SongCount = count(domain.ItemQuery{ParentID: it.ID, Kinds: []domain.ItemKind{domain.ItemTrack}})
		d.ChildCount, d.RecursiveItemCount = d.SongCount, d.SongCount
	case domain.ItemTrack:
		if album := c.item(s, it.ParentID); album != nil {
			d.Album, d.AlbumID = album.Title, jfID(album.ID)
			ai := pickImages(c.images(s, album.ID), album.Kind)
			d.AlbumPrimaryImageTag = ai.primary
			if d.ImageTags["Primary"] == "" && ai.primary != "" {
				d.ImageTags["Primary"] = ai.primary // served for the song too
			}
		}
		if f := s.audioFile(c.ctx, it.ID); f != nil {
			a := s.fileAudio(c.ctx, f)
			if a != nil {
				if d.NormalizationGain = a.TrackGain; d.NormalizationGain == nil {
					d.NormalizationGain = a.AlbumGain
				}
			}
			d.HasLyrics = a != nil && (a.HasLyrics || a.SidecarLyrics)
		}
		names := library.TrackArtists(it)
		if len(names) == 0 && artist != nil {
			names = []string{artist.Title}
		}
		d.Artists = names
		for _, n := range names {
			id := jfID(uuid.NewSHA1(genreSpace, []byte("artist:"+music.Fold(n))).String())
			if artist != nil && music.Fold(n) == music.Fold(artist.Title) {
				id = jfID(artist.ID)
			} else if a, err := s.Store.Items().GetByGroupKey(c.ctx, it.LibraryID, "artist:"+music.Fold(n)); err == nil {
				id = jfID(a.ID)
			}
			d.ArtistItems = append(d.ArtistItems, jfNameID{n, id})
		}
	}
}

// musicFilters reads Jellyfin's artist and album filters. empty is true when
// nothing can match.
func (s *jfServer) musicFilters(r *http.Request, c *jfCtx, q *domain.ItemQuery) (empty bool) {
	for _, name := range []string{"AlbumArtistIds", "ArtistIds", "ContributingArtistIds", "AlbumIds"} {
		ids := jfList(r, name)
		if len(ids) == 0 {
			continue
		}
		it := c.item(s, fromJFID(ids[0]))
		if it == nil {
			return true
		}
		q.ParentID, q.Recursive, q.LibraryIDs, q.TopLevel = it.ID, name != "AlbumIds", nil, false
	}
	if len(q.Kinds) == 0 {
		for _, m := range jfList(r, "MediaTypes") {
			if strings.EqualFold(m, "Audio") {
				q.Kinds = []domain.ItemKind{domain.ItemTrack}
				q.TopLevel = false
			}
		}
	}
	return false
}

// ── audio ────────────────────────────────────────────────────────────────

// Containers an app may name for a file of ours.
var jfAudioContainers = map[string][]string{
	"mp4": {"mp4", "m4a", "m4b", "mov"}, "ogg": {"ogg", "oga", "opus"}, "matroska": {"mkv", "mka", "webm", "webma"},
	"mkv": {"mkv", "mka", "webm", "webma"}, "mp3": {"mp3"}, "flac": {"flac"}, "wav": {"wav"}, "aac": {"aac"},
}

func mainAudioCodec(src *jfMediaSource) string {
	if a := probe.MainAudio(src.streams); a != nil {
		return strings.ToLower(a.Codec)
	}
	return ""
}

// audioDirectOK reports whether the app can play the file as it is: its
// container (and codec) is in the app's list, and its bitrate is allowed.
func audioDirectOK(r *http.Request, src *jfMediaSource) bool {
	if max := jfQueryInt(r, "MaxStreamingBitrate", 0); max > 0 && src.file.Bitrate != nil && *src.file.Bitrate > int64(max) {
		return false
	}
	list := jfList(r, "Container")
	if len(list) == 0 {
		return true
	}
	names := jfAudioContainers[src.file.Container]
	if names == nil {
		names = []string{src.file.Container}
	}
	codec := mainAudioCodec(src)
	for _, entry := range list {
		cont, wantCodec, _ := strings.Cut(strings.ToLower(entry), "|")
		if slices.Contains(names, cont) && (wantCodec == "" || wantCodec == codec) {
			return true
		}
	}
	return false
}

// pickAudioFormat chooses what to convert to from the app's wishes.
func pickAudioFormat(codec, container string) string {
	for _, v := range []string{strings.ToLower(codec), strings.ToLower(container)} {
		switch v {
		case "mp3":
			return "mp3"
		case "aac", "m4a", "mp4", "adts":
			return "aac"
		case "opus", "ogg", "oga", "webm", "webma":
			return "opus"
		}
	}
	return "mp3"
}

// jfAudio answers /Audio/{id}/universal and /Audio/{id}/stream[.ext].
func (s *jfServer) jfAudio(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(r.PathValue("file"))
	universal := name == "universal" || strings.HasPrefix(name, "universal.")
	if !universal && name != "stream" && !strings.HasPrefix(name, "stream.") {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	it, ok := s.visibleItem(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	if it.Kind != domain.ItemTrack && it.Kind != domain.ItemAudiobook {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	msid := jfQuery(r, "MediaSourceId")
	sources, err := s.mediaSources(r.Context(), it, &msid)
	if err != nil || len(sources) == 0 {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	src := sources[0]
	codec, container := jfQuery(r, "AudioCodec"), jfQuery(r, "TranscodingContainer")
	// An audiobook in several files is always one converted stream.
	paths, err := s.partPaths(r, src)
	if err != nil {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	if len(paths) > 1 {
		s.jfConvert(w, r, paths, codec, container)
		return
	}
	if universal {
		if audioDirectOK(r, src) {
			s.jfStream(w, r)
			return
		}
	} else {
		ext := strings.TrimPrefix(path.Ext(name), ".")
		if c := jfQuery(r, "Container"); c != "" {
			ext = c
		}
		static := jfQueryBool(r, "static")
		names := jfAudioContainers[src.file.Container]
		same := ext == "" || slices.Contains(names, strings.ToLower(ext)) || strings.EqualFold(ext, src.file.Container)
		if (static != nil && *static) || (same && (codec == "" || strings.EqualFold(codec, mainAudioCodec(src))) &&
			jfQuery(r, "AudioBitRate") == "" && jfQuery(r, "MaxStreamingBitrate") == "") {
			s.jfStream(w, r)
			return
		}
		container = ext
	}
	s.jfConvert(w, r, paths, codec, container)
}

// partPaths lists a source's files in order, checked to be inside the library.
func (s *jfServer) partPaths(r *http.Request, src *jfMediaSource) ([]string, error) {
	files, err := s.Store.Media().ListFilesByVersion(r.Context(), src.version.ID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range files {
		if f.MissingSince != nil {
			continue
		}
		p, _, err := s.safeFile(r, f.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, db.ErrNotFound
	}
	return out, nil
}

// jfConvert streams files converted as the app asks.
func (s *jfServer) jfConvert(w http.ResponseWriter, r *http.Request, paths []string, codec, container string) {
	format := pickAudioFormat(codec, container)
	kbps := 192
	if format == "opus" {
		kbps = 128
	}
	// The lowest of the bitrates the app asks for.
	want := 0
	for _, p := range []string{"AudioBitRate", "MaxStreamingBitrate"} {
		if v := jfQueryInt(r, p, 0) / 1000; v > 0 && (want == 0 || v < want) {
			want = v
		}
	}
	if want > 0 {
		kbps = want
	}
	kbps = max(64, min(kbps, audioFormats[format].maxKbps))
	startMs := ticksToMs(int64(jfQueryInt(r, "StartTimeTicks", 0)))
	if err := s.convertAudio(w, r, paths, format, kbps, startMs, 0); err != nil {
		jfError(w, http.StatusServiceUnavailable, err.Error())
	}
}

// audioPlaybackInfo answers PlaybackInfo for a song: the file to play as it
// is, and an MP3 conversion for apps that cannot.
func (s *jfServer) audioPlaybackInfo(w http.ResponseWriter, r *http.Request, it *domain.Item) {
	var req jfPlaybackInfoReq
	if r.Method == http.MethodPost {
		if err := decodeJF(r, &req); err != nil {
			jfError(w, http.StatusBadRequest, "Invalid request")
			return
		}
	}
	msid := jfQuery(r, "MediaSourceId")
	if msid == "" {
		msid = req.MediaSourceID
	}
	sources, err := s.mediaSources(r.Context(), it, &msid)
	if err != nil {
		s.Log.Error("media sources", "err", err)
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	if len(sources) == 0 {
		jfJSON(w, http.StatusOK, map[string]any{"MediaSources": []any{}, "ErrorCode": "NoCompatibleStream"})
		return
	}
	p := &jfPlay{userID: s.user(r).ID, itemID: it.ID, audio: -1, sub: -1, versionID: sources[0].version.ID}
	if v := int64Param(r, "MaxStreamingBitrate", req.MaxStreamingBitrate); v != nil && *v > 0 {
		p.maxRate = *v
	}
	s.newPlay(p)
	token := parseJFAuth(r).Token
	for _, src := range sources {
		direct := p.maxRate == 0 || src.file.Bitrate == nil || *src.file.Bitrate <= p.maxRate || !src.SupportsTranscoding
		if n, err := s.Store.Media().CountFilesInVersion(r.Context(), src.version.ID); err == nil && n > 1 {
			direct = false // several files: only as one converted stream
			if it.RuntimeMs != nil {
				t := msToTicks(*it.RuntimeMs)
				src.RunTimeTicks = &t
			}
		}
		src.SupportsDirectPlay, src.SupportsDirectStream = direct, direct
		q := url.Values{"MediaSourceId": {src.ID}, "PlaySessionId": {p.id}, "api_key": {token}}
		if direct {
			q.Set("static", "true")
			src.DirectStreamURL = "/Audio/" + jfID(it.ID) + "/stream?" + q.Encode()
			q.Del("static")
		}
		if src.SupportsTranscoding {
			kbps := 192
			if p.maxRate > 0 {
				kbps = int(max(64, min(320, p.maxRate/1000)))
			}
			q.Set("AudioCodec", "mp3")
			q.Set("AudioBitRate", strconv.Itoa(kbps*1000))
			src.TranscodingURL = "/Audio/" + jfID(it.ID) + "/stream.mp3?" + q.Encode()
			src.TranscodingSubProtocol, src.TranscodingContainer = "http", "mp3"
		}
	}
	jfJSON(w, http.StatusOK, map[string]any{"MediaSources": sources, "PlaySessionId": p.id})
}

// ── artists, genres, mixes ───────────────────────────────────────────────

// jfArtists lists artists like /Items with IncludeItemTypes=MusicArtist.
func (s *jfServer) jfArtists(w http.ResponseWriter, r *http.Request) {
	r2 := r.Clone(r.Context())
	q := r2.URL.Query()
	for k := range q {
		if strings.EqualFold(k, "IncludeItemTypes") || strings.EqualFold(k, "Recursive") {
			q.Del(k)
		}
	}
	q.Set("IncludeItemTypes", "MusicArtist")
	q.Set("Recursive", "true")
	r2.URL.RawQuery = q.Encode()
	s.jfItems(w, r2)
}

// jfArtistByName finds an artist by name in the music libraries the user sees.
func (s *jfServer) jfArtistByName(w http.ResponseWriter, r *http.Request) {
	c := s.newCtx(r)
	libs, err := s.views(c.ctx, c.user)
	if err != nil {
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	for _, l := range libs {
		if l.Kind != domain.LibraryMusic {
			continue
		}
		if a, err := s.Store.Items().GetByGroupKey(c.ctx, l.ID, "artist:"+music.Fold(r.PathValue("name"))); err == nil {
			if vis, err := s.Store.Items().Visible(c.ctx, c.user.ID, a.ID); err == nil && vis {
				jfJSON(w, http.StatusOK, s.dto(c, a, nil, true))
				return
			}
		}
	}
	jfError(w, http.StatusNotFound, "Not found")
}

// jfInstantMix plays songs like the given one: the same artist's, then the
// same genre's, then others from the library, shuffled.
func (s *jfServer) jfInstantMix(w http.ResponseWriter, r *http.Request) {
	c := s.newCtx(r)
	raw := r.PathValue("id")
	if raw == "" {
		raw = jfQuery(r, "id")
	}
	limit := jfQueryInt(r, "Limit", 200)
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	tracks := domain.ItemQuery{UserID: c.user.ID, Kinds: []domain.ItemKind{domain.ItemTrack}, Sort: domain.QuerySortRandom}
	var picks []string
	seen := map[string]bool{}
	add := func(q domain.ItemQuery, n int) {
		q.Limit = n + len(seen)
		ids, _, err := s.Store.Items().Query(c.ctx, q)
		if err != nil {
			return
		}
		for _, id := range ids {
			if !seen[id] && len(picks) < limit {
				seen[id] = true
				picks = append(picks, id)
			}
		}
	}
	id := fromJFID(raw)
	if pl, err := s.Store.Playlists().Get(c.ctx, id); err == nil && pl.UserID == c.user.ID {
		entries, _ := s.entriesOf(c.ctx, pl)
		for _, e := range entries {
			if it := c.item(s, e.ItemID); it != nil && it.ShowID != "" {
				q := tracks
				q.ParentID, q.Recursive = it.ShowID, true
				add(q, 5)
			}
		}
	} else if it := c.item(s, id); it != nil && it.Kind.Music() {
		if vis, err := s.Store.Items().Visible(c.ctx, c.user.ID, it.ID); err != nil || !vis {
			jfError(w, http.StatusNotFound, "Not found")
			return
		}
		if it.Kind == domain.ItemTrack {
			seen[it.ID] = true
			picks = append(picks, it.ID)
		}
		artist := it.ShowID
		if it.Kind == domain.ItemArtist {
			artist = it.ID
		}
		q := tracks
		q.ParentID, q.Recursive = artist, true
		add(q, limit/3)
		if tags, err := s.Store.Metadata().ItemTags(c.ctx, it.ID); err == nil {
			for _, t := range tags {
				if t.Kind == "genre" {
					q := tracks
					q.LibraryIDs, q.Genre = []string{it.LibraryID}, naming.Fold(t.Name)
					add(q, limit/3)
				}
			}
		}
		q = tracks
		q.LibraryIDs = []string{it.LibraryID}
		add(q, limit)
	} else {
		// A genre's id or name.
		name := ""
		for _, g := range s.genres(c, "") {
			if genreID(g.Name) == jfID(id) || strings.EqualFold(g.Name, raw) || strings.EqualFold(c.genre(s, g.Name), raw) {
				name = g.Name
			}
		}
		if name == "" {
			jfError(w, http.StatusNotFound, "Not found")
			return
		}
		q := tracks
		q.Genre = naming.Fold(name)
		add(q, limit)
	}
	// The seed first, the rest shuffled.
	if len(picks) > 1 {
		rest := picks[1:]
		rand.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
	}
	items := s.dtos(c, picks, false)
	jfJSON(w, http.StatusOK, jfItemsResult{Items: items, TotalRecordCount: len(items)})
}

// ── playlists ────────────────────────────────────────────────────────────

// ownPlaylist finds a playlist of the signed-in user by Jellyfin id.
func (s *jfServer) ownPlaylist(r *http.Request, raw string) *domain.Playlist {
	p, err := s.Store.Playlists().Get(r.Context(), fromJFID(raw))
	if err != nil || p.UserID != s.user(r).ID {
		return nil
	}
	return p
}

func (s *jfServer) playlistsViewDto() *jfItemDto {
	return &jfItemDto{Name: "Playlists", ServerID: s.serverID, ID: playlistsViewID, Etag: playlistsViewID[:16],
		SortName: "playlists", ProviderIds: map[string]string{}, IsFolder: true, Type: "CollectionFolder",
		CollectionType: "playlists", LocationType: "FileSystem", MediaType: "Unknown", ImageTags: map[string]string{},
		BackdropImageTags: []string{}, UserData: &jfUserData{Key: playlistsViewID, ItemID: playlistsViewID}}
}

// playlistCover is the image shown for a playlist: its first album cover.
func (s *jfServer) playlistCover(c *jfCtx, p *domain.Playlist) string {
	entries, err := s.entriesOf(c.ctx, p)
	if err != nil {
		return ""
	}
	var ids []string
	for _, e := range entries[:min(len(entries), 20)] {
		ids = append(ids, e.ItemID)
	}
	cards, _ := s.Store.Items().Cards(c.ctx, p.UserID, ids)
	for _, cd := range cards {
		if cd.PosterID != "" {
			return cd.PosterID
		}
	}
	return ""
}

func (s *jfServer) playlistDto(c *jfCtx, p *domain.Playlist) *jfItemDto {
	_ = s.runSmart(c.ctx, p) // a smart playlist counts what its rules pick now
	d := &jfItemDto{Name: p.Name, ServerID: s.serverID, ID: jfID(p.ID), Etag: jfID(p.ID)[:16], DateCreated: jfTime(p.CreatedAt),
		CanDelete: true, SortName: strings.ToLower(p.Name), ProviderIds: map[string]string{}, IsFolder: true, Type: "Playlist",
		ParentID: playlistsViewID, LocationType: "FileSystem", MediaType: "Audio", ImageTags: map[string]string{},
		BackdropImageTags: []string{}, UserData: &jfUserData{Key: jfID(p.ID), ItemID: jfID(p.ID)}}
	n := int(p.Count)
	d.ChildCount, d.RecursiveItemCount, d.SongCount = &n, &n, &n
	t := msToTicks(p.DurationMs)
	d.RunTimeTicks = &t
	if img := s.playlistCover(c, p); img != "" {
		d.ImageTags["Primary"] = img
		one := 1.0
		d.PrimaryImageAspectRatio = &one
	}
	return d
}

// playlistEntries answers a playlist's songs, each with its entry id.
func (s *jfServer) playlistEntries(c *jfCtx, p *domain.Playlist, offset, limit int) jfItemsResult {
	entries, err := s.entriesOf(c.ctx, p)
	out := jfItemsResult{Items: []*jfItemDto{}, StartIndex: offset}
	if err != nil {
		return out
	}
	ids := make([]string, len(entries))
	for i, e := range entries {
		ids[i] = e.ItemID
	}
	cards, _ := s.Store.Items().Cards(c.ctx, c.user.ID, ids)
	visible := map[string]*domain.ItemCard{}
	for _, cd := range cards {
		visible[cd.ID] = cd
	}
	built := map[string]*jfItemDto{}
	var all []*jfItemDto
	for _, e := range entries {
		cd := visible[e.ItemID]
		if cd == nil {
			continue
		}
		base := built[e.ItemID]
		if base == nil {
			it := c.item(s, e.ItemID)
			if it == nil {
				continue
			}
			base = s.dto(c, it, cd, false)
			built[e.ItemID] = base
		}
		d := *base
		d.PlaylistItemID = jfID(e.ID)
		all = append(all, &d)
	}
	out.TotalRecordCount = len(all)
	if offset < len(all) {
		all = all[offset:]
		if limit > 0 && limit < len(all) {
			all = all[:limit]
		}
		out.Items = all
	}
	return out
}

// jfPlaylistQuery answers /Items for playlists: the playlists view, a
// playlist's songs, or IncludeItemTypes=Playlist. ok is false for other queries.
func (s *jfServer) jfPlaylistQuery(w http.ResponseWriter, r *http.Request, c *jfCtx) bool {
	parent := jfQuery(r, "ParentId")
	types := jfList(r, "IncludeItemTypes")
	onlyPlaylists := len(types) > 0 && slices.ContainsFunc(types, func(t string) bool { return strings.EqualFold(t, "Playlist") })
	offset, limit := max(0, jfQueryInt(r, "StartIndex", 0)), jfQueryInt(r, "Limit", 0)
	if parent != "" {
		if jfID(fromJFID(parent)) == playlistsViewID {
			onlyPlaylists = true
		} else if p := s.ownPlaylist(r, parent); p != nil {
			jfJSON(w, http.StatusOK, s.playlistEntries(c, p, offset, limit))
			return true
		} else if onlyPlaylists {
			// Playlists inside a library: none (they live in the playlists view).
			jfJSON(w, http.StatusOK, jfItemsResult{Items: []*jfItemDto{}})
			return true
		}
	}
	if !onlyPlaylists {
		return false
	}
	lists, err := s.Store.Playlists().ListByUser(c.ctx, c.user.ID)
	if err != nil {
		jfError(w, http.StatusInternalServerError, "Error")
		return true
	}
	term := strings.ToLower(strings.TrimSpace(jfQuery(r, "SearchTerm")))
	var all []*jfItemDto
	for _, p := range lists {
		if term == "" || strings.Contains(strings.ToLower(p.Name), term) {
			all = append(all, s.playlistDto(c, p))
		}
	}
	out := jfItemsResult{Items: []*jfItemDto{}, TotalRecordCount: len(all), StartIndex: offset}
	if offset < len(all) {
		all = all[offset:]
		if limit > 0 && limit < len(all) {
			all = all[:limit]
		}
		out.Items = all
	}
	jfJSON(w, http.StatusOK, out)
	return true
}

// jfSmartRefused answers an app that tries to change the songs of a smart
// playlist: they come from rules, which only the web app edits.
func jfSmartRefused(w http.ResponseWriter, p *domain.Playlist) bool {
	if p.Rules == nil {
		return false
	}
	jfError(w, http.StatusForbidden, "A smart playlist cannot be changed from here; edit its rules in the web app")
	return true
}

// jfIDList reads ids given as a comma list in the query or a JSON array.
func jfIDList(r *http.Request, name string, body []string) []string {
	ids := jfList(r, name)
	if len(ids) == 0 {
		for _, b := range body {
			ids = append(ids, strings.Split(b, ",")...)
		}
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, fromJFID(id))
		}
	}
	return out
}

// addSongs appends the songs (albums and artists give theirs) the user may see.
func (s *jfServer) addSongs(r *http.Request, p *domain.Playlist, ids []string) error {
	if len(ids) > 1000 {
		return errors.New("too many items")
	}
	tracks, err := s.expandTracks(r.Context(), p.UserID, ids)
	if err != nil {
		return err
	}
	n, err := s.Store.Playlists().CountEntries(r.Context(), p.ID)
	if err != nil {
		return err
	}
	if n+int64(len(tracks)) > domain.MaxPlaylistEntries {
		return errors.New("the playlist is full")
	}
	if len(tracks) == 0 {
		return nil
	}
	_, err = s.Store.Playlists().AddEntries(r.Context(), p.ID, tracks, db.Now())
	return err
}

func (s *jfServer) jfCreatePlaylist(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string   `json:"Name"`
		Ids  []string `json:"Ids"`
	}
	if err := decodeJF(r, &body); err != nil {
		jfError(w, http.StatusBadRequest, "Invalid request")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = strings.TrimSpace(jfQuery(r, "Name"))
	}
	if name == "" || len([]rune(name)) > 200 {
		jfError(w, http.StatusBadRequest, "A playlist needs a name")
		return
	}
	if !s.roomForJFPlaylist(w, r) {
		return
	}
	p := &domain.Playlist{UserID: s.user(r).ID, Name: name}
	if err := s.Store.Playlists().Insert(r.Context(), p); err != nil {
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	if err := s.addSongs(r, p, jfIDList(r, "Ids", body.Ids)); err != nil {
		jfError(w, http.StatusBadRequest, err.Error())
		return
	}
	jfJSON(w, http.StatusOK, map[string]string{"Id": jfID(p.ID)})
}

// jfPlaylistInfo answers GET /Playlists/{id}: who may use it and its songs.
func (s *jfServer) jfPlaylistInfo(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(r, r.PathValue("id"))
	if p == nil {
		jfError(w, http.StatusNotFound, "Playlist not found")
		return
	}
	entries, _ := s.entriesOf(r.Context(), p)
	ids := []string{}
	for _, e := range entries {
		ids = append(ids, jfID(e.ItemID))
	}
	jfJSON(w, http.StatusOK, map[string]any{"OpenAccess": false, "Shares": []any{}, "ItemIds": ids})
}

// jfUpdatePlaylist renames a playlist (POST /Playlists/{id}).
func (s *jfServer) jfUpdatePlaylist(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(r, r.PathValue("id"))
	if p == nil {
		jfError(w, http.StatusNotFound, "Playlist not found")
		return
	}
	var body struct {
		Name *string `json:"Name"`
	}
	if err := decodeJF(r, &body); err != nil {
		jfError(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if body.Name != nil {
		name := strings.TrimSpace(*body.Name)
		if name == "" || len([]rune(name)) > 200 {
			jfError(w, http.StatusBadRequest, "A playlist needs a name")
			return
		}
		if err := s.Store.Playlists().Rename(r.Context(), p.ID, name, db.Now()); err != nil {
			jfError(w, http.StatusInternalServerError, "Error")
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *jfServer) jfPlaylistItems(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(r, r.PathValue("id"))
	if p == nil {
		jfError(w, http.StatusNotFound, "Playlist not found")
		return
	}
	jfJSON(w, http.StatusOK, s.playlistEntries(s.newCtx(r), p, max(0, jfQueryInt(r, "StartIndex", 0)), jfQueryInt(r, "Limit", 0)))
}

func (s *jfServer) jfAddToPlaylist(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(r, r.PathValue("id"))
	if p == nil {
		jfError(w, http.StatusNotFound, "Playlist not found")
		return
	}
	if jfSmartRefused(w, p) {
		return
	}
	if err := s.addSongs(r, p, jfIDList(r, "Ids", nil)); err != nil {
		jfError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *jfServer) jfRemoveFromPlaylist(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(r, r.PathValue("id"))
	if p == nil {
		jfError(w, http.StatusNotFound, "Playlist not found")
		return
	}
	if jfSmartRefused(w, p) {
		return
	}
	for _, id := range jfIDList(r, "EntryIds", nil) {
		if err := s.Store.Playlists().RemoveEntry(r.Context(), p.ID, id, db.Now()); err != nil && !errors.Is(err, db.ErrNotFound) {
			jfError(w, http.StatusInternalServerError, "Error")
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// jfMovePlaylistItem moves an entry to a new place (0 is the first).
func (s *jfServer) jfMovePlaylistItem(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(r, r.PathValue("id"))
	if p == nil {
		jfError(w, http.StatusNotFound, "Playlist not found")
		return
	}
	if jfSmartRefused(w, p) {
		return
	}
	to, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || to < 0 {
		jfError(w, http.StatusBadRequest, "Invalid index")
		return
	}
	entries, err := s.Store.Playlists().Entries(r.Context(), p.ID)
	if err != nil {
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	want := fromJFID(r.PathValue("item"))
	ids := make([]string, 0, len(entries))
	from := -1
	for i, e := range entries {
		ids = append(ids, e.ID)
		if e.ID == want {
			from = i
		}
	}
	if from < 0 {
		jfError(w, http.StatusNotFound, "Entry not found")
		return
	}
	moved := ids[from]
	ids = append(ids[:from], ids[from+1:]...)
	to = min(to, len(ids))
	ids = append(ids[:to], append([]string{moved}, ids[to:]...)...)
	if err := s.Store.Playlists().SetOrder(r.Context(), p.ID, ids, db.Now()); err != nil {
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// jfDeleteItem deletes a playlist; library items are not deleted here.
func (s *jfServer) jfDeleteItem(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(r, r.PathValue("id"))
	if p == nil {
		jfError(w, http.StatusForbidden, "Only your playlists can be deleted")
		return
	}
	if err := s.Store.Playlists().Delete(r.Context(), p.ID); err != nil {
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// bookChapters lists an audiobook's chapters on the whole book's timeline.
func (s *jfServer) bookChapters(c *jfCtx, it *domain.Item) []any {
	_, chapters, _, err := s.audiobookParts(c.ctx, it)
	if err != nil || len(chapters) < 2 {
		return nil
	}
	out := make([]any, len(chapters))
	for i, ch := range chapters {
		out[i] = map[string]any{"StartPositionTicks": msToTicks(ch.StartMs), "Name": ch.Title,
			"ImageDateModified": "0001-01-01T00:00:00.0000000Z"}
	}
	return out
}
