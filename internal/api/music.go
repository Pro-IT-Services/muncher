package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library"
	"muncher/internal/library/naming"
	"muncher/internal/probe"
	"muncher/internal/smartpl"
)

// Music for the web app: browsing a music library, track lists, playing
// (as the file is, or converted for the browser), and playlists.

type trackJSON struct {
	ID         string   `json:"id"`
	EntryID    string   `json:"entryId,omitempty"` // a playlist's entry
	Title      string   `json:"title"`
	Artists    []string `json:"artists"`
	AlbumID    string   `json:"albumId"`
	AlbumTitle string   `json:"albumTitle"`
	ArtistID   string   `json:"artistId"`
	ArtistName string   `json:"artistName"`
	Disc       *int     `json:"disc,omitempty"`
	Number     *int     `json:"number,omitempty"`
	Year       *int     `json:"year,omitempty"`
	RuntimeMs  *int64   `json:"runtimeMs,omitempty"`
	PosterID   string   `json:"posterId,omitempty"`
	Favorite   bool     `json:"favorite"`
	Rating     int      `json:"rating"` // the signed-in person's thumbs: 1, -1 or 0
	PlayCount  int      `json:"playCount"`
	FileID     string   `json:"fileId,omitempty"`
	Container  string   `json:"container,omitempty"`
	Codec      string   `json:"codec,omitempty"`
	Bitrate    *int64   `json:"bitrate,omitempty"`
	SampleRate *int     `json:"sampleRate,omitempty"`
	Channels   *int     `json:"channels,omitempty"`
	// From the file's tags; absent when it has none.
	ReplayGain *replayGainJSON `json:"replayGain,omitempty"`
	Gapless    *gaplessJSON    `json:"gapless,omitempty"`
}

// trackList describes tracks the user may see, in the order of ids.
func (s *server) trackList(ctx context.Context, userID string, ids []string) ([]trackJSON, error) {
	cards, err := s.Store.Items().Cards(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	parents := map[string]*domain.Item{}
	parent := func(id string) *domain.Item {
		if id == "" {
			return nil
		}
		if p, ok := parents[id]; ok {
			return p
		}
		p, _ := s.Store.Items().Get(ctx, id)
		parents[id] = p
		return p
	}
	out := make([]trackJSON, 0, len(cards))
	for _, c := range cards {
		if c.Kind != domain.ItemTrack {
			continue
		}
		it, err := s.Store.Items().Get(ctx, c.ID)
		if err != nil {
			continue
		}
		t := trackJSON{ID: it.ID, Title: it.Title, Artists: library.TrackArtists(it), Disc: it.ParentIndexNumber,
			Number: it.IndexNumber, Year: it.Year, RuntimeMs: it.RuntimeMs, PosterID: c.PosterID, AlbumID: it.ParentID,
			ArtistID: it.ShowID}
		if a := parent(it.ParentID); a != nil {
			t.AlbumTitle = a.Title
		}
		if a := parent(it.ShowID); a != nil {
			t.ArtistName = a.Title
		}
		if len(t.Artists) == 0 {
			t.Artists = []string{t.ArtistName}
		}
		if ud, err := s.Store.UserData().Get(ctx, userID, it.ID); err == nil {
			t.Favorite, t.PlayCount = ud.Favorite, ud.PlayCount
		} else if !errors.Is(err, db.ErrNotFound) {
			return nil, err
		}
		if n, err := s.Store.Recommend().Rating(ctx, userID, it.ID); err == nil {
			t.Rating = n
		}
		if f := s.audioFile(ctx, it.ID); f != nil {
			t.FileID, t.Container, t.Bitrate = f.ID, f.Container, f.Bitrate
			t.ReplayGain, t.Gapless = audioJSON(s.fileAudio(ctx, f))
			if streams, err := s.Store.Media().ListStreams(ctx, f.ID); err == nil {
				if a := probe.MainAudio(streams); a != nil {
					t.Codec, t.SampleRate, t.Channels = a.Codec, a.SampleRate, a.Channels
				}
			}
		}
		out = append(out, t)
	}
	return out, nil
}

// audioFile is the track's first present file.
func (s *server) audioFile(ctx context.Context, itemID string) *domain.MediaFile {
	versions, err := s.Store.Media().ListVersions(ctx, itemID)
	if err != nil {
		return nil
	}
	for _, v := range versions {
		files, err := s.Store.Media().ListFilesByVersion(ctx, v.ID)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.MissingSince == nil {
				return f
			}
		}
	}
	return nil
}

// tracksUnder lists the tracks of an album (in order), an artist (albums
// oldest first) or a playlist, or the track itself; only ones the user may see.
func (s *server) tracksUnder(ctx context.Context, userID, id string) ([]string, error) {
	if pl, err := s.Store.Playlists().Get(ctx, id); err == nil {
		if pl.UserID != userID {
			return nil, db.ErrNotFound
		}
		entries, err := s.entriesOf(ctx, pl)
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(entries))
		for i, e := range entries {
			ids[i] = e.ItemID
		}
		return ids, nil
	}
	it, err := s.Store.Items().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	q := domain.ItemQuery{UserID: userID, ParentID: it.ID, Kinds: []domain.ItemKind{domain.ItemTrack}, Sort: domain.QuerySortIndex}
	switch it.Kind {
	case domain.ItemTrack:
		return []string{it.ID}, nil
	case domain.ItemAlbum:
		ids, _, err := s.Store.Items().Query(ctx, q)
		return ids, err
	case domain.ItemArtist:
		albums, _, err := s.Store.Items().Query(ctx, domain.ItemQuery{UserID: userID, ParentID: it.ID,
			Kinds: []domain.ItemKind{domain.ItemAlbum}, Sort: domain.QuerySortYear})
		if err != nil {
			return nil, err
		}
		var out []string
		for _, a := range albums {
			q.ParentID = a
			ids, _, err := s.Store.Items().Query(ctx, q)
			if err != nil {
				return nil, err
			}
			out = append(out, ids...)
		}
		return out, nil
	}
	return nil, nil
}

// libraryMusic lists a music library's albums, artists or tracks.
func (s *server) libraryMusic(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	lib, err := s.Store.Libraries().Get(ctx, r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get library", err)
		return
	}
	kinds := map[string]domain.ItemKind{"albums": domain.ItemAlbum, "artists": domain.ItemArtist, "tracks": domain.ItemTrack}
	kind, ok := kinds[r.PathValue("view")]
	if !ok || lib.Kind != domain.LibraryMusic {
		writeError(w, http.StatusNotFound, "not_found", "choose albums, artists or tracks of a music library")
		return
	}
	q := r.URL.Query()
	limit, ok := queryLimit(w, r, 100, 500)
	if !ok {
		return
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	user := principal(r).User.ID
	iq := domain.ItemQuery{UserID: user, LibraryIDs: []string{lib.ID}, Kinds: []domain.ItemKind{kind}, Limit: limit, Offset: max(0, offset)}
	switch q.Get("sort") {
	case "", "title":
		iq.Sort = domain.QuerySortTitle
	case "added":
		iq.Sort, iq.Desc = domain.QuerySortAdded, true
	case "year":
		iq.Sort, iq.Desc = domain.QuerySortYear, true
	case "played":
		iq.Sort, iq.Desc = domain.QuerySortPlayed, true
	case "random":
		iq.Sort = domain.QuerySortRandom
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "sort must be title, added, year, played or random")
		return
	}
	if g := q.Get("genre"); g != "" {
		iq.Genre = naming.Fold(g)
	}
	if q.Get("favorites") == "true" {
		yes := true
		iq.Favorite = &yes
	}
	if l := strings.ToLower(q.Get("letter")); l != "" {
		iq.NameStartsWith = l
	}
	ids, total, err := s.Store.Items().Query(ctx, iq)
	if err != nil {
		s.internalError(w, "list music", err)
		return
	}
	if kind == domain.ItemTrack {
		tracks, err := s.trackList(ctx, user, ids)
		if err != nil {
			s.internalError(w, "list tracks", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"total": total, "items": tracks})
		return
	}
	cards, err := s.Store.Items().Cards(ctx, user, ids)
	if err != nil {
		s.internalError(w, "list music", err)
		return
	}
	out := toCards(cards)
	artists := map[string]string{}
	for i := range out {
		if id := out[i].ShowID; id != "" {
			if _, ok := artists[id]; !ok {
				if a, err := s.Store.Items().Get(ctx, id); err == nil {
					artists[id] = a.Title
				}
			}
			out[i].ShowTitle = artists[id]
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": total, "items": out})
}

// itemTracks lists the tracks of an album, artist or track.
func (s *server) itemTracks(w http.ResponseWriter, r *http.Request) {
	user := principal(r).User.ID
	ids, err := s.tracksUnder(r.Context(), user, r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "tracks", err)
		return
	}
	tracks, err := s.trackList(r.Context(), user, ids)
	if err != nil {
		s.internalError(w, "tracks", err)
		return
	}
	writeJSON(w, http.StatusOK, tracks)
}

// listened records how far a track was played when it stopped.
func (s *server) listened(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PositionMs int64 `json:"positionMs"`
		DurationMs int64 `json:"durationMs"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	d, err := library.Listened(r.Context(), s.Store, principal(r).User.ID, r.PathValue("id"), req.PositionMs, req.DurationMs)
	switch {
	case errors.Is(err, library.ErrNotPlayable):
		writeError(w, http.StatusUnprocessableEntity, "not_playable", "only tracks are listened to")
	case err != nil:
		s.libraryError(w, "listened", err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"played": d.Played, "playCount": d.PlayCount})
	}
}

// setFavorite marks an item as one of the user's favourites, or not.
func (s *server) setFavorite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Favorite bool `json:"favorite"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	d, err := library.SetFavorite(r.Context(), s.Store, principal(r).User.ID, r.PathValue("id"), req.Favorite)
	if err != nil {
		s.libraryError(w, "favorite", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"favorite": d.Favorite})
}

// ── converting audio for the browser ────────────────────────────────────

// gainFilter is the FFmpeg filter for a gain in dB. A boost could clip, so a
// limiter just below full scale follows; level=0 keeps it from scaling the
// output back up to full scale (its default), which would undo the gain.
func gainFilter(db float64) string {
	f := "volume=" + strconv.FormatFloat(db, 'f', 2, 64) + "dB:precision=float"
	if db > 0 {
		f += ",alimiter=limit=0.97:level=0"
	}
	return f
}

// maxStreamGainDB bounds the gain a client may ask a converted stream for.
const maxStreamGainDB = 30

var audioFormats = map[string]struct {
	codec, muxer, contentType string
	maxKbps                   int
}{
	"mp3":  {"libmp3lame", "mp3", "audio/mpeg", 320},
	"aac":  {"aac", "adts", "audio/aac", 320},
	"opus": {"libopus", "ogg", "audio/ogg", 256},
}

// audioSlots caps how many conversions run at once; audioPerUser caps how
// many of them one account may hold, so one user cannot take them all.
var (
	audioSlots   = make(chan struct{}, 8)
	audioMu      sync.Mutex
	audioByUser  = map[string]int{}
	audioPerUser = 2
)

// takeAudioSlot reserves a conversion for user; the release func gives it back.
func takeAudioSlot(user string) (func(), bool) {
	audioMu.Lock()
	if audioByUser[user] >= audioPerUser {
		audioMu.Unlock()
		return nil, false
	}
	audioByUser[user]++
	audioMu.Unlock()
	undo := func() {
		audioMu.Lock()
		if audioByUser[user]--; audioByUser[user] <= 0 {
			delete(audioByUser, user)
		}
		audioMu.Unlock()
	}
	select {
	case audioSlots <- struct{}{}:
		return func() { <-audioSlots; undo() }, true
	default:
		undo()
		return nil, false
	}
}

// audioStream sends a track converted to MP3, AAC or Opus, from startMs on,
// for browsers that cannot play the file as it is (FLAC in Safari, ALAC,
// WMA …). It streams as FFmpeg works; seeking asks again with a new start.
func (s *server) audioStream(w http.ResponseWriter, r *http.Request) {
	path, _, err := s.safeFile(r, r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "file not available")
		return
	}
	q := r.URL.Query()
	name := q.Get("format")
	if name == "" {
		name = "mp3"
	}
	f, ok := audioFormats[name]
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "format must be mp3, aac or opus")
		return
	}
	kbps := 192
	if v := q.Get("bitrate"); v != "" {
		if kbps, err = strconv.Atoi(v); err != nil || kbps < 32 || kbps > f.maxKbps {
			writeError(w, http.StatusBadRequest, "bad_request", "bitrate must be between 32 and "+strconv.Itoa(f.maxKbps)+" kbit/s")
			return
		}
	}
	startMs, _ := strconv.ParseInt(q.Get("startMs"), 10, 64)
	// The player works out the gain (ReplayGain, clipping protection, the
	// person's setting) and asks for it; the server only applies a number.
	gainDB := 0.0
	if v := q.Get("gainDb"); v != "" {
		if gainDB, err = strconv.ParseFloat(v, 64); err != nil || math.IsNaN(gainDB) || gainDB < -maxStreamGainDB || gainDB > maxStreamGainDB {
			writeError(w, http.StatusBadRequest, "bad_request", "gainDb must be a number of dB between -"+strconv.Itoa(maxStreamGainDB)+" and "+strconv.Itoa(maxStreamGainDB))
			return
		}
	}
	switch err := s.convertAudio(w, r, []string{path}, name, kbps, startMs, gainDB); {
	case errors.Is(err, errNoFFmpeg):
		writeError(w, http.StatusServiceUnavailable, "no_ffmpeg", "converting needs FFmpeg on the server")
	case errors.Is(err, errAudioBusy):
		writeError(w, http.StatusServiceUnavailable, "busy", "too many songs are being converted; try again shortly")
	}
}

var (
	errNoFFmpeg  = errors.New("converting needs FFmpeg on the server")
	errAudioBusy = errors.New("too many songs are being converted")
)

// convertAudio streams files, one after the other, converted to one of
// audioFormats (an audiobook's parts become one stream). It returns an
// error, without answering, only when it cannot start.
func (s *server) convertAudio(w http.ResponseWriter, r *http.Request, paths []string, name string, kbps int, startMs int64, gainDB float64) error {
	f := audioFormats[name]
	if s.Playback == nil || s.Playback.FFmpeg == "" {
		return errNoFFmpeg
	}
	user := ""
	if p := principal(r); p != nil && p.User != nil {
		user = p.User.ID
	}
	release, ok := takeAudioSlot(user)
	if !ok {
		return errAudioBusy
	}
	defer release()
	args := []string{"-v", "error", "-nostdin"}
	if startMs > 0 {
		args = append(args, "-ss", strconv.FormatFloat(float64(startMs)/1000, 'f', 3, 64))
	}
	if len(paths) == 1 {
		// "file:" keeps a path that looks like an option or a protocol a path.
		args = append(args, "-i", "file:"+paths[0])
	} else {
		// FFmpeg's concat list: one quoted path per line.
		list, err := os.CreateTemp("", "muncher-parts-*.txt")
		if err != nil {
			return err
		}
		defer os.Remove(list.Name())
		var b strings.Builder
		b.WriteString("ffconcat version 1.0\n")
		for _, p := range paths {
			if strings.ContainsAny(p, "\r\n") {
				list.Close()
				return errors.New("a part's name cannot be listed")
			}
			b.WriteString("file '" + strings.ReplaceAll(p, "'", `'\''`) + "'\n")
		}
		if _, err := list.WriteString(b.String()); err != nil {
			list.Close()
			return err
		}
		list.Close()
		args = append(args, "-f", "concat", "-safe", "0", "-i", "file:"+list.Name())
	}
	args = append(args, "-map", "0:a:0", "-vn", "-sn", "-dn", "-map_metadata", "-1")
	if gainDB != 0 {
		args = append(args, "-af", gainFilter(gainDB))
	}
	args = append(args,
		"-c:a", f.codec, "-b:a", strconv.Itoa(kbps)+"k", "-f", f.muxer, "pipe:1")
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Hour)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.Playback.FFmpeg, args...)
	h := w.Header()
	h.Set("Content-Type", f.contentType)
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	// A client that stops reading must not hold the conversion: each write
	// has a deadline, and FFmpeg gets a moment to exit once cancelled.
	cmd.Stdout = flushWriter{w: w, rc: http.NewResponseController(w)}
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Run(); err != nil && ctx.Err() == nil {
		s.Log.Warn("audio conversion", "file", paths[0], "err", err)
	}
	return nil
}

// flushWriter sends each piece to the client as soon as it is written.
type flushWriter struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

func (f flushWriter) Write(p []byte) (int, error) {
	if f.rc != nil {
		_ = f.rc.SetWriteDeadline(time.Now().Add(time.Minute))
	}
	n, err := f.w.Write(p)
	if fl, ok := f.w.(http.Flusher); ok {
		fl.Flush()
	}
	return n, err
}

// ── playlists ────────────────────────────────────────────────────────────

type playlistJSON struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Count      int64     `json:"count"`
	DurationMs int64     `json:"durationMs"`
	UpdatedAt  time.Time `json:"updatedAt"`
	PosterIDs  []string  `json:"posterIds"` // up to four album covers
	// Smart is set for a smart playlist: its rules. Its tracks have no entryId.
	Smart *domain.SmartRules `json:"smart,omitempty"`
	// InvalidRules: the stored rules fail the checks; the playlist has no songs until they are fixed.
	InvalidRules bool `json:"invalidRules,omitempty"`
	// Tracks is nil in lists and always set (maybe empty) for one playlist.
	Tracks *[]trackJSON `json:"tracks,omitempty"`
}

func (s *server) playlistOut(ctx context.Context, userID string, p *domain.Playlist, withTracks bool) (playlistJSON, error) {
	out := playlistJSON{ID: p.ID, Name: p.Name, Count: p.Count, DurationMs: p.DurationMs, UpdatedAt: p.UpdatedAt, PosterIDs: []string{}}
	entries, err := s.entriesOf(ctx, p)
	if err != nil {
		return out, err
	}
	out.Count, out.DurationMs, out.Smart, out.InvalidRules = p.Count, p.DurationMs, p.Rules, p.InvalidRules
	ids := make([]string, len(entries))
	for i, e := range entries {
		ids[i] = e.ItemID
	}
	if !withTracks {
		// The covers come from the first few distinct albums.
		cards, err := s.Store.Items().Cards(ctx, userID, ids[:min(len(ids), 40)])
		if err != nil {
			return out, err
		}
		seen := map[string]bool{}
		for _, c := range cards {
			if c.PosterID != "" && !seen[c.PosterID] && len(out.PosterIDs) < 4 {
				seen[c.PosterID] = true
				out.PosterIDs = append(out.PosterIDs, c.PosterID)
			}
		}
		return out, nil
	}
	tracks, err := s.trackList(ctx, userID, ids)
	if err != nil {
		return out, err
	}
	// Give each track its entry; a track listed twice takes the entries in turn.
	byItem := map[string][]string{}
	for _, e := range entries {
		byItem[e.ItemID] = append(byItem[e.ItemID], e.ID)
	}
	// trackList keeps one row per distinct id: repeat rows for repeated entries.
	byID := map[string]trackJSON{}
	for _, t := range tracks {
		byID[t.ID] = t
	}
	list := []trackJSON{}
	out.Tracks = &list
	for _, e := range entries {
		if t, ok := byID[e.ItemID]; ok {
			if p.Rules == nil {
				t.EntryID = e.ID
			}
			list = append(list, t)
			if t.PosterID != "" && len(out.PosterIDs) < 4 && !containsStr(out.PosterIDs, t.PosterID) {
				out.PosterIDs = append(out.PosterIDs, t.PosterID)
			}
		}
	}
	return out, nil
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ownPlaylist loads a playlist of the signed-in user; others' are not found.
func (s *server) ownPlaylist(w http.ResponseWriter, r *http.Request) (*domain.Playlist, bool) {
	p, err := s.Store.Playlists().Get(r.Context(), r.PathValue("id"))
	if err != nil || p.UserID != principal(r).User.ID {
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			s.internalError(w, "get playlist", err)
			return nil, false
		}
		writeError(w, http.StatusNotFound, "not_found", "no such playlist")
		return nil, false
	}
	return p, true
}

func playlistName(w http.ResponseWriter, name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 200 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "a playlist needs a name of up to 200 characters")
		return "", false
	}
	return name, true
}

func (s *server) listPlaylists(w http.ResponseWriter, r *http.Request) {
	user := principal(r).User.ID
	list, err := s.Store.Playlists().ListByUser(r.Context(), user)
	if err != nil {
		s.internalError(w, "list playlists", err)
		return
	}
	out := make([]playlistJSON, 0, len(list))
	for _, p := range list {
		pj, err := s.playlistOut(r.Context(), user, p, false)
		if err != nil {
			s.internalError(w, "list playlists", err)
			return
		}
		out = append(out, pj)
	}
	writeJSON(w, http.StatusOK, out)
}

// expandTracks turns albums, artists and playlists into their tracks. A smart
// playlist runs a query, so one request takes each at most once and at most
// maxSmartPerRequest of them (errTooManySmart).
func (s *server) expandTracks(ctx context.Context, userID string, ids []string) ([]string, error) {
	var out []string
	smart := map[string]bool{}
	for _, id := range ids {
		if pl, err := s.Store.Playlists().Get(ctx, id); err == nil && pl.Rules != nil && pl.UserID == userID {
			if smart[id] {
				continue
			}
			if smart[id] = true; len(smart) > maxSmartPerRequest {
				return nil, errTooManySmart
			}
		}
		tracks, err := s.tracksUnder(ctx, userID, id)
		if errors.Is(err, db.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		// Only tracks the user may see.
		cards, err := s.Store.Items().Cards(ctx, userID, tracks)
		if err != nil {
			return nil, err
		}
		for _, c := range cards {
			if c.Kind == domain.ItemTrack {
				out = append(out, c.ID)
			}
		}
	}
	return out, nil
}

func (s *server) addToPlaylist(ctx context.Context, w http.ResponseWriter, userID string, p *domain.Playlist, itemIDs []string) bool {
	if len(itemIDs) > 1000 {
		writeError(w, http.StatusBadRequest, "bad_request", "add at most 1000 items at a time")
		return false
	}
	tracks, err := s.expandTracks(ctx, userID, itemIDs)
	if err != nil {
		if errors.Is(err, errTooManySmart) {
			writeError(w, http.StatusUnprocessableEntity, "too_many_smart", err.Error())
			return false
		}
		s.internalError(w, "playlist tracks", err)
		return false
	}
	n, err := s.Store.Playlists().CountEntries(ctx, p.ID)
	if err != nil {
		s.internalError(w, "playlist size", err)
		return false
	}
	if n+int64(len(tracks)) > domain.MaxPlaylistEntries {
		writeError(w, http.StatusUnprocessableEntity, "too_many", "a playlist holds up to "+strconv.Itoa(domain.MaxPlaylistEntries)+" songs")
		return false
	}
	if len(tracks) == 0 {
		return true
	}
	if _, err := s.Store.Playlists().AddEntries(ctx, p.ID, tracks, db.Now()); err != nil {
		s.internalError(w, "add to playlist", err)
		return false
	}
	return true
}

func (s *server) createPlaylist(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string             `json:"name"`
		ItemIDs []string           `json:"itemIds"`
		Smart   *domain.SmartRules `json:"smart"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	name, ok := playlistName(w, req.Name)
	if !ok {
		return
	}
	user := principal(r).User.ID
	p := &domain.Playlist{UserID: user, Name: name}
	if !s.roomForPlaylist(w, r.Context(), user, req.Smart != nil) {
		return
	}
	if req.Smart != nil {
		if len(req.ItemIDs) > 0 {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "a smart playlist is made of rules, not songs")
			return
		}
		canon, _, err := smartpl.Compile(*req.Smart)
		if s.smartError(w, "create playlist", err) {
			return
		}
		p.Rules = &canon
	}
	if err := s.Store.Playlists().Insert(r.Context(), p); err != nil {
		s.internalError(w, "create playlist", err)
		return
	}
	if len(req.ItemIDs) > 0 && !s.addToPlaylist(r.Context(), w, user, p, req.ItemIDs) {
		return
	}
	p, err := s.Store.Playlists().Get(r.Context(), p.ID)
	if err != nil {
		s.internalError(w, "get playlist", err)
		return
	}
	out, err := s.playlistOut(r.Context(), user, p, true)
	if err != nil {
		s.internalError(w, "get playlist", err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *server) getPlaylist(w http.ResponseWriter, r *http.Request) {
	p, ok := s.ownPlaylist(w, r)
	if !ok {
		return
	}
	out, err := s.playlistOut(r.Context(), p.UserID, p, true)
	if err != nil {
		s.internalError(w, "get playlist", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) renamePlaylist(w http.ResponseWriter, r *http.Request) {
	p, ok := s.ownPlaylist(w, r)
	if !ok {
		return
	}
	var req struct {
		Name  *string            `json:"name"`
		Smart *domain.SmartRules `json:"smart"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == nil && req.Smart == nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "send a name, rules or both")
		return
	}
	var name string
	if req.Name != nil {
		if name, ok = playlistName(w, *req.Name); !ok {
			return
		}
	}
	var rules domain.SmartRules
	if req.Smart != nil {
		if p.Rules == nil {
			writeError(w, http.StatusConflict, "not_smart", "only a smart playlist has rules")
			return
		}
		var err error
		if rules, _, err = smartpl.Compile(*req.Smart); s.smartError(w, "edit playlist", err) {
			return
		}
	}
	now := db.Now()
	if req.Name != nil {
		if err := s.Store.Playlists().Rename(r.Context(), p.ID, name, now); err != nil {
			s.internalError(w, "rename playlist", err)
			return
		}
	}
	if req.Smart != nil {
		if err := s.Store.Playlists().SetRules(r.Context(), p.ID, rules, now); err != nil {
			s.internalError(w, "edit playlist", err)
			return
		}
	}
	s.getPlaylist(w, r)
}

func (s *server) deletePlaylist(w http.ResponseWriter, r *http.Request) {
	p, ok := s.ownPlaylist(w, r)
	if !ok {
		return
	}
	if err := s.Store.Playlists().Delete(r.Context(), p.ID); err != nil {
		s.internalError(w, "delete playlist", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) addPlaylistEntries(w http.ResponseWriter, r *http.Request) {
	p, ok := s.ownPlaylist(w, r)
	if !ok || !manualOnly(w, p) {
		return
	}
	var req struct {
		ItemIDs []string `json:"itemIds"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !s.addToPlaylist(r.Context(), w, p.UserID, p, req.ItemIDs) {
		return
	}
	s.getPlaylist(w, r)
}

func (s *server) removePlaylistEntry(w http.ResponseWriter, r *http.Request) {
	p, ok := s.ownPlaylist(w, r)
	if !ok || !manualOnly(w, p) {
		return
	}
	err := s.Store.Playlists().RemoveEntry(r.Context(), p.ID, r.PathValue("entry"), db.Now())
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such entry")
	case err != nil:
		s.internalError(w, "remove from playlist", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// orderPlaylist sets the order of a playlist: every entry id, once.
func (s *server) orderPlaylist(w http.ResponseWriter, r *http.Request) {
	p, ok := s.ownPlaylist(w, r)
	if !ok || !manualOnly(w, p) {
		return
	}
	var req struct {
		EntryIDs []string `json:"entryIds"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	entries, err := s.Store.Playlists().Entries(r.Context(), p.ID)
	if err != nil {
		s.internalError(w, "playlist entries", err)
		return
	}
	have := make([]string, len(entries))
	for i, e := range entries {
		have[i] = e.ID
	}
	want := append([]string(nil), req.EntryIDs...)
	sort.Strings(have)
	sort.Strings(want)
	if strings.Join(have, ",") != strings.Join(want, ",") {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "list every entry of the playlist exactly once")
		return
	}
	if err := s.Store.Playlists().SetOrder(r.Context(), p.ID, req.EntryIDs, db.Now()); err != nil {
		s.internalError(w, "order playlist", err)
		return
	}
	s.getPlaylist(w, r)
}
