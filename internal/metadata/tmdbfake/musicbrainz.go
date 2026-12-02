package tmdbfake

import (
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"

	"muncher/internal/music"
)

// A stand-in for MusicBrainz (/mb/ws/2/) and the Cover Art Archive (/caa/),
// with a few artists and albums.

// MusicArtist is a MusicBrainz artist.
type MusicArtist struct {
	ID, Name, SortName, Begin string
	Genres                    []string
}

// MusicAlbum is a MusicBrainz release group.
type MusicAlbum struct {
	GroupID, ReleaseID, Title, Date, ArtistID string
	Genres                                    []string
	Cover                                     bool
}

// Artists and Albums are the music catalogue.
var (
	Artists = []MusicArtist{
		{ID: "a74b1b7f-71a5-4011-9441-d0b5e4122711", Name: "Radiohead", SortName: "Radiohead", Begin: "1985",
			Genres: []string{"alternative rock", "art rock"}},
		{ID: "87c5dedd-371d-4a53-9f7f-80522fb7f3cb", Name: "Björk", SortName: "Björk", Begin: "1965-11-21",
			Genres: []string{"electronic"}},
		{ID: "b10bbbfc-cf9e-42e0-be17-e2c3e1d2600d", Name: "The Beatles", SortName: "Beatles, The", Begin: "1960",
			Genres: []string{"rock", "pop"}},
	}
	Albums = []MusicAlbum{
		{GroupID: "b1392450-e666-3926-a536-22c65f834433", ReleaseID: "0b6b4ba0-d36f-47bd-b4ea-6a5b91842d29",
			Title: "OK Computer", Date: "1997-05-21", ArtistID: "a74b1b7f-71a5-4011-9441-d0b5e4122711", Cover: true,
			Genres: []string{"alternative rock"}},
		{GroupID: "f4e9ad19-b2a6-3b4f-9e14-0b2f0e5bd7aa", Title: "Homogenic", Date: "1997-09-22",
			ArtistID: "87c5dedd-371d-4a53-9f7f-80522fb7f3cb", Cover: false, Genres: []string{"electronic", "trip hop"}},
		{GroupID: "9162580e-5df4-32de-80cc-f45a8d8a9b1d", Title: "Abbey Road", Date: "1969-09-26",
			ArtistID: "b10bbbfc-cf9e-42e0-be17-e2c3e1d2600d", Cover: true, Genres: []string{"rock"}},
	}
	// MusicRequests counts MusicBrainz requests.
	MusicRequests atomic.Int64
)

func tags(names []string) []map[string]any {
	out := []map[string]any{}
	for i, n := range names {
		out = append(out, map[string]any{"name": n, "count": 10 - i})
	}
	return out
}

func artistJSON(a MusicArtist, score int) map[string]any {
	return map[string]any{"id": a.ID, "name": a.Name, "sort-name": a.SortName, "score": score, "type": "Group",
		"genres": tags(a.Genres), "life-span": map[string]any{"begin": a.Begin}}
}

func artistByID(id string) *MusicArtist {
	for i := range Artists {
		if Artists[i].ID == id {
			return &Artists[i]
		}
	}
	return nil
}

func albumJSON(al MusicAlbum, score int) map[string]any {
	credit := []map[string]any{}
	if a := artistByID(al.ArtistID); a != nil {
		credit = append(credit, map[string]any{"name": a.Name, "artist": map[string]any{"id": a.ID, "name": a.Name}})
	}
	return map[string]any{"id": al.GroupID, "title": al.Title, "score": score, "primary-type": "Album",
		"first-release-date": al.Date, "genres": tags(al.Genres), "artist-credit": credit}
}

// phrase reads `field:"value"` out of a search query.
func phrase(q, field string) string {
	i := strings.Index(q, field+`:"`)
	if i < 0 {
		return ""
	}
	rest := q[i+len(field)+2:]
	var b strings.Builder
	for j := 0; j < len(rest); j++ {
		switch rest[j] {
		case '\\':
			if j+1 < len(rest) {
				j++
				b.WriteByte(rest[j])
			}
		case '"':
			return b.String()
		default:
			b.WriteByte(rest[j])
		}
	}
	return b.String()
}

func (s *Server) musicBrainz(w http.ResponseWriter, r *http.Request) {
	MusicRequests.Add(1)
	if !strings.HasPrefix(r.Header.Get("User-Agent"), "Muncher/") {
		http.Error(w, `{"error":"a user agent is required"}`, http.StatusForbidden)
		return
	}
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/mb/ws/2"), "/")
	parts := strings.Split(path, "/")
	q := r.URL.Query().Get("query")
	switch {
	case path == "artist":
		name := phrase(q, "artist")
		out := []map[string]any{}
		for _, a := range Artists {
			if music.Fold(a.Name) == music.Fold(name) {
				out = append(out, artistJSON(a, 100))
			}
		}
		writeJSON(w, map[string]any{"artists": out})
	case len(parts) == 2 && parts[0] == "artist":
		if a := artistByID(parts[1]); a != nil {
			writeJSON(w, artistJSON(*a, 100))
			return
		}
		http.NotFound(w, r)
	case path == "release-group":
		title, artist := phrase(q, "releasegroup"), phrase(q, "artist")
		out := []map[string]any{}
		for _, al := range Albums {
			a := artistByID(al.ArtistID)
			if music.Fold(al.Title) == music.Fold(title) && (artist == "" || (a != nil && music.Fold(a.Name) == music.Fold(artist))) {
				out = append(out, albumJSON(al, 100))
			}
		}
		writeJSON(w, map[string]any{"release-groups": out})
	case len(parts) == 2 && parts[0] == "release-group":
		for _, al := range Albums {
			if al.GroupID == parts[1] {
				writeJSON(w, albumJSON(al, 100))
				return
			}
		}
		http.NotFound(w, r)
	case len(parts) == 2 && parts[0] == "release":
		for _, al := range Albums {
			if al.ReleaseID != "" && al.ReleaseID == parts[1] {
				writeJSON(w, map[string]any{"id": al.ReleaseID, "release-group": map[string]any{"id": al.GroupID}})
				return
			}
		}
		http.NotFound(w, r)
	default:
		http.NotFound(w, r)
	}
}

// coverArt answers like the Cover Art Archive: a JSON listing, and the
// front cover as a redirect to the image.
func (s *Server) coverArt(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/caa"), "/"), "/")
	if len(parts) < 2 || parts[0] != "release-group" {
		http.NotFound(w, r)
		return
	}
	var al *MusicAlbum
	for i := range Albums {
		if Albums[i].GroupID == parts[1] && Albums[i].Cover {
			al = &Albums[i]
		}
	}
	if al == nil {
		http.NotFound(w, r)
		return
	}
	switch {
	case len(parts) == 2:
		writeJSON(w, map[string]any{"images": []map[string]any{{"front": true, "image": s.ImageBase + "/cover-" + al.GroupID[:8] + ".jpg"}}})
	case len(parts) == 3 && strings.HasPrefix(parts[2], "front"):
		http.Redirect(w, r, s.ImageBase+"/cover-"+url.PathEscape(al.GroupID[:8])+".jpg", http.StatusTemporaryRedirect)
	default:
		http.NotFound(w, r)
	}
}
