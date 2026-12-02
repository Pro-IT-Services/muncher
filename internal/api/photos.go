package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/images"
	"muncher/internal/photos"
)

// Photos for the web app: a photo library's timeline, albums, places and
// videos; a photo's details; and its pictures (thumbnails and views made
// by the renderer, or the file as it is).

type photoCard struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"` // photo or homevideo
	Title      string `json:"title"`
	TakenAt    string `json:"takenAt"`
	Width      *int   `json:"width,omitempty"`
	Height     *int   `json:"height,omitempty"`
	Format     string `json:"format,omitempty"`
	DurationMs *int64 `json:"durationMs,omitempty"`
	Favorite   bool   `json:"favorite"`
	AlbumID    string `json:"albumId,omitempty"`
	Version    string `json:"v"` // changes when the file does: for caching pictures
}

// photoFile is an item's first present file.
func (s *server) photoFile(ctx context.Context, itemID string) (*domain.MediaFile, *domain.Version) {
	versions, err := s.Store.Media().ListVersions(ctx, itemID)
	if err != nil {
		return nil, nil
	}
	for _, v := range versions {
		files, err := s.Store.Media().ListFilesByVersion(ctx, v.ID)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.MissingSince == nil {
				return f, v
			}
		}
	}
	return nil, nil
}

func (s *server) photoCards(ctx context.Context, userID string, ids []string) []photoCard {
	out := make([]photoCard, 0, len(ids))
	for _, id := range ids {
		it, err := s.Store.Items().Get(ctx, id)
		if err != nil {
			continue
		}
		c := photoCard{ID: it.ID, Kind: string(it.Kind), Title: it.Title, TakenAt: it.PremiereDate, AlbumID: it.ParentID}
		if f, v := s.photoFile(ctx, it.ID); f != nil {
			c.Version = f.ContentHash
			if len(c.Version) > 12 {
				c.Version = c.Version[:12]
			}
			c.Width, c.Height, c.Format, c.DurationMs = v.Width, v.Height, f.Container, f.DurationMs
		}
		if pi, err := s.Store.Photos().Get(ctx, it.ID); err == nil {
			c.Width, c.Height, c.Format = pi.Width, pi.Height, pi.Format
		}
		if ud, err := s.Store.UserData().Get(ctx, userID, it.ID); err == nil {
			c.Favorite = ud.Favorite
		}
		out = append(out, c)
	}
	return out
}

// photoLibrary loads a photo library, answering when it is not one.
func (s *server) photoLibrary(w http.ResponseWriter, r *http.Request) (*domain.Library, bool) {
	lib, err := s.Store.Libraries().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get library", err)
		return nil, false
	}
	if lib.Kind != domain.LibraryPhotos {
		writeError(w, http.StatusNotFound, "not_found", "not a photo library")
		return nil, false
	}
	return lib, true
}

// libraryPhotos lists photos and videos: the whole timeline, one album's,
// one month's or one place's.
func (s *server) libraryPhotos(w http.ResponseWriter, r *http.Request) {
	lib, ok := s.photoLibrary(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, ok := queryLimit(w, r, 200, 1000)
	if !ok {
		return
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	user := principal(r).User.ID
	iq := domain.ItemQuery{UserID: user, LibraryIDs: []string{lib.ID}, Limit: limit, Offset: max(0, offset),
		Kinds: []domain.ItemKind{domain.ItemPhoto, domain.ItemHomeVideo}, Sort: domain.QuerySortPremiere, Desc: true,
		Country: q.Get("country"), Region: q.Get("region"), City: q.Get("city"), Month: q.Get("month")}
	switch q.Get("kind") {
	case "photo":
		iq.Kinds = []domain.ItemKind{domain.ItemPhoto}
	case "video":
		iq.Kinds = []domain.ItemKind{domain.ItemHomeVideo}
	}
	if a := q.Get("album"); a != "" {
		iq.ParentID, iq.LibraryIDs = a, nil
		iq.Desc = false // an album reads from its first photo
		if q.Get("order") == "newest" {
			iq.Desc = true
		}
	}
	if q.Get("favorites") == "true" {
		yes := true
		iq.Favorite = &yes
	}
	if q.Get("sort") == "added" {
		iq.Sort, iq.Desc = domain.QuerySortAdded, true
	}
	ids, total, err := s.Store.Items().Query(r.Context(), iq)
	if err != nil {
		s.internalError(w, "list photos", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": total, "items": s.photoCards(r.Context(), user, ids)})
}

type albumJSON struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Count   int64  `json:"count"`  // photos and videos directly in it
	Albums  int64  `json:"albums"` // albums in it
	CoverID string `json:"coverId,omitempty"`
	CoverV  string `json:"coverV,omitempty"`
}

// albumCover is an album's newest photo, looking into its albums too.
func (s *server) albumCover(ctx context.Context, userID, albumID string, depth int) string {
	ids, _, err := s.Store.Items().Query(ctx, domain.ItemQuery{UserID: userID, ParentID: albumID,
		Kinds: []domain.ItemKind{domain.ItemPhoto}, Sort: domain.QuerySortPremiere, Desc: true, Limit: 1})
	if err == nil && len(ids) > 0 {
		return ids[0]
	}
	if depth > 3 {
		return ""
	}
	subs, _, err := s.Store.Items().Query(ctx, domain.ItemQuery{UserID: userID, ParentID: albumID,
		Kinds: []domain.ItemKind{domain.ItemPhotoAlbum}, Sort: domain.QuerySortTitle, Limit: 5})
	if err != nil {
		return ""
	}
	for _, sub := range subs {
		if c := s.albumCover(ctx, userID, sub, depth+1); c != "" {
			return c
		}
	}
	return ""
}

// libraryAlbums lists the albums at the top of a library or in an album.
func (s *server) libraryAlbums(w http.ResponseWriter, r *http.Request) {
	lib, ok := s.photoLibrary(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	user := principal(r).User.ID
	iq := domain.ItemQuery{UserID: user, Kinds: []domain.ItemKind{domain.ItemPhotoAlbum}, Sort: domain.QuerySortTitle}
	if p := r.URL.Query().Get("parent"); p != "" {
		iq.ParentID = p
	} else {
		iq.LibraryIDs, iq.TopLevel = []string{lib.ID}, true
	}
	ids, _, err := s.Store.Items().Query(ctx, iq)
	if err != nil {
		s.internalError(w, "list albums", err)
		return
	}
	count := func(parent string, kinds ...domain.ItemKind) int64 {
		_, n, _ := s.Store.Items().Query(ctx, domain.ItemQuery{UserID: user, ParentID: parent, Kinds: kinds, Limit: 1})
		return n
	}
	out := make([]albumJSON, 0, len(ids))
	for _, id := range ids {
		it, err := s.Store.Items().Get(ctx, id)
		if err != nil {
			continue
		}
		a := albumJSON{ID: it.ID, Title: it.Title, Count: count(it.ID, domain.ItemPhoto, domain.ItemHomeVideo),
			Albums: count(it.ID, domain.ItemPhotoAlbum), CoverID: s.albumCover(ctx, user, it.ID, 0)}
		if a.CoverID != "" {
			if f, _ := s.photoFile(ctx, a.CoverID); f != nil && len(f.ContentHash) >= 12 {
				a.CoverV = f.ContentHash[:12]
			}
		}
		out = append(out, a)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) libraryPlaces(w http.ResponseWriter, r *http.Request) {
	lib, ok := s.photoLibrary(w, r)
	if !ok {
		return
	}
	pl, err := s.Store.Photos().Places(r.Context(), principal(r).User.ID, lib.ID)
	if err != nil {
		s.internalError(w, "list places", err)
		return
	}
	out := make([]map[string]any, len(pl))
	for i, p := range pl {
		out[i] = map[string]any{"country": p.Country, "countryCode": p.CountryCode, "region": p.Region, "city": p.City,
			"count": p.Count, "coverId": p.CoverID}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) libraryMonths(w http.ResponseWriter, r *http.Request) {
	lib, ok := s.photoLibrary(w, r)
	if !ok {
		return
	}
	ms, err := s.Store.Photos().Months(r.Context(), principal(r).User.ID, lib.ID)
	if err != nil {
		s.internalError(w, "list months", err)
		return
	}
	out := make([]map[string]any, len(ms))
	for i, m := range ms {
		out[i] = map[string]any{"month": m.Month, "count": m.Count}
	}
	writeJSON(w, http.StatusOK, out)
}

// photoDetail is a photo's or home video's details and its album path.
func (s *server) photoDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	it, err := s.Store.Items().Get(ctx, r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get item", err)
		return
	}
	if it.Kind != domain.ItemPhoto && it.Kind != domain.ItemHomeVideo {
		writeError(w, http.StatusNotFound, "not_found", "not a photo or home video")
		return
	}
	cards := s.photoCards(ctx, principal(r).User.ID, []string{it.ID})
	out := map[string]any{"photo": cards[0]}
	if f, _ := s.photoFile(ctx, it.ID); f != nil {
		out["file"] = map[string]any{"id": f.ID, "size": f.Size, "name": baseName(f.Path), "container": f.Container}
	}
	if pi, err := s.Store.Photos().Get(ctx, it.ID); err == nil {
		out["exif"] = map[string]any{"camera": cameraName(pi.CameraMake, pi.CameraModel),
			"lens": pi.Lens, "exposure": pi.Exposure, "aperture": pi.Aperture, "iso": pi.ISO, "focalMm": pi.FocalMm}
		if pi.Latitude != nil {
			out["place"] = map[string]any{"latitude": pi.Latitude, "longitude": pi.Longitude, "altitude": pi.Altitude,
				"city": pi.City, "region": pi.Region, "country": pi.Country}
		}
	} else if !errors.Is(err, db.ErrNotFound) {
		s.internalError(w, "photo details", err)
		return
	}
	var path []map[string]string
	for p := it.ParentID; p != "" && len(path) < 20; {
		a, err := s.Store.Items().Get(ctx, p)
		if err != nil {
			break
		}
		path = append([]map[string]string{{"id": a.ID, "title": a.Title}}, path...)
		p = a.ParentID
	}
	out["albums"] = path
	writeJSON(w, http.StatusOK, out)
}

// cameraName joins maker and model the way people say it: "Canon EOS R6",
// and "NIKON Z 6" rather than "NIKON CORPORATION NIKON Z 6".
func cameraName(make, model string) string {
	make, model = strings.TrimSpace(make), strings.TrimSpace(model)
	first, _, _ := strings.Cut(make, " ")
	switch {
	case model == "":
		return make
	case make == "" || (first != "" && strings.HasPrefix(strings.ToUpper(model), strings.ToUpper(first))):
		return model
	}
	return make + " " + model
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// photoPicture sends a thumbnail, a screen-sized view, or the photo as it is.
func (s *server) photoPicture(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	it, err := s.Store.Items().Get(ctx, r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get item", err)
		return
	}
	if it.Kind != domain.ItemPhoto && it.Kind != domain.ItemHomeVideo {
		writeError(w, http.StatusNotFound, "not_found", "not a photo or home video")
		return
	}
	f, _ := s.photoFile(ctx, it.ID)
	if f == nil {
		writeError(w, http.StatusNotFound, "not_found", "file not available")
		return
	}
	path, _, err := s.safeFile(r, f.ID)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "file not available")
		return
	}
	src := photos.Source{FileID: f.ID, Path: path, ContentHash: f.ContentHash, Format: f.Container, Orientation: 1}
	if it.Kind == domain.ItemHomeVideo {
		src.Format = "video"
	} else if pi, err := s.Store.Photos().Get(ctx, it.ID); err == nil {
		src.Format, src.Orientation = pi.Format, pi.Orientation
	}
	size := photos.Size(r.PathValue("size"))
	if size == "original" {
		if it.Kind == domain.ItemPhoto && photos.BrowserFormat(src.Format) && src.Orientation <= 1 {
			fh, err := os.Open(path)
			if err != nil {
				writeError(w, http.StatusNotFound, "not_found", "file not available")
				return
			}
			defer fh.Close()
			st, err := fh.Stat()
			if err != nil {
				writeError(w, http.StatusNotFound, "not_found", "file not available")
				return
			}
			w.Header().Set("Cache-Control", "private, max-age=86400")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
			w.Header().Set("Content-Type", map[string]string{"jpeg": "image/jpeg", "png": "image/png", "webp": "image/webp", "gif": "image/gif"}[src.Format])
			http.ServeContent(w, r, "", st.ModTime(), fh)
			return
		}
		size = photos.View // turned the right way up, or a format browsers cannot show
	}
	if !photos.ValidSize(size) {
		writeError(w, http.StatusNotFound, "not_found", "sizes are thumb, view and original")
		return
	}
	if s.Photos == nil {
		writeError(w, http.StatusServiceUnavailable, "no_ffmpeg", "pictures need FFmpeg on the server")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	pic, err := s.Photos.Picture(ctx, src, size)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.Log.Warn("photo picture", "item", it.ID, "err", err)
		}
		writeError(w, http.StatusUnprocessableEntity, "unreadable", "a picture of this file could not be made")
		return
	}
	images.Serve(w, r, pic)
}
