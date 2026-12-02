package tmdbfake

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Titles that are not in the test libraries, so they can be requested.
func init() {
	Movies = append(Movies,
		Movie{ID: 157336, IMDb: "tt0816692", Title: "Interstellar", Date: "2014-11-05", Runtime: 169,
			Genres: []string{"Adventure", "Drama", "Science Fiction"}, Rating: 8.4, Popularity: 140, Cert: "PG-13",
			Overview: "A team of explorers travel through a wormhole in space.", Directors: []Credit{{525, "Christopher Nolan", ""}},
			Cast: []Credit{{10297, "Matthew McConaughey", "Cooper"}, {1813, "Anne Hathaway", "Brand"}}},
		Movie{ID: 872585, IMDb: "tt15398776", Title: "Oppenheimer", Date: "2023-07-19", Runtime: 181,
			Genres: []string{"Drama", "History"}, Rating: 8.1, Popularity: 160, Cert: "R",
			Overview: "The story of J. Robert Oppenheimer's role in the development of the atomic bomb."},
		Movie{ID: 999001, Title: "Starfall", Date: "2099-05-01", Runtime: 120, Genres: []string{"Science Fiction"},
			Popularity: 35, Overview: "Not out yet: an upcoming film for the Upcoming list."},
	)
	Shows = append(Shows,
		Show{ID: 63639, IMDb: "tt3230854", TVDB: 280619, Name: "The Expanse", Date: "2015-12-14", Countries: []string{"US"},
			Genres: []string{"Sci-Fi & Fantasy", "Drama"}, Networks: []string{"Syfy"}, Rating: 8.2, Popularity: 110,
			Status: "Ended", Overview: "Hundreds of years in the future, humans have colonised the solar system.",
			Seasons: map[int][]Episode{
				1: {{1, "Dulcinea", "", "2015-12-14", 44}, {2, "The Big Empty", "", "2015-12-15", 44}},
				2: {{1, "Safe", "", "2017-02-01", 44}, {2, "Doors & Corners", "", "2017-02-01", 44}},
				3: {{1, "Fight or Flight", "", "2018-04-11", 44}, {2, "Not yet aired", "", "2099-01-01", 44}},
			}},
	)
	for i := range Shows {
		switch Shows[i].ID {
		case 1396:
			Shows[i].TVDB, Shows[i].IMDb = 81189, "tt0903747"
		case 95396:
			Shows[i].TVDB = 371980
		}
	}
}

type listEntry struct {
	movie      *Movie
	show       *Show
	popularity float64
}

func (s *Server) entryJSON(e listEntry, withType bool) map[string]any {
	if e.movie != nil {
		m := e.movie
		out := map[string]any{"id": m.ID, "title": m.Title, "original_title": firstOr(m.OriginalTitle, m.Title),
			"release_date": m.Date, "overview": m.Overview, "popularity": m.Popularity, "vote_average": m.Rating, "vote_count": 1000,
			"poster_path": s.poster("poster", m.ID), "backdrop_path": s.poster("backdrop", m.ID)}
		if withType {
			out["media_type"] = "movie"
		}
		return out
	}
	sh := e.show
	out := map[string]any{"id": sh.ID, "name": sh.Name, "original_name": firstOr(sh.OriginalName, sh.Name),
		"first_air_date": sh.Date, "overview": sh.Overview, "popularity": sh.Popularity, "vote_average": sh.Rating, "vote_count": 500,
		"origin_country": sh.Countries, "poster_path": s.poster("tvposter", sh.ID), "backdrop_path": s.poster("tvbackdrop", sh.ID)}
	if withType {
		out["media_type"] = "tv"
	}
	return out
}

// list serves a page of 20 entries, most popular (or best rated) first.
func (s *Server) list(w http.ResponseWriter, q url.Values, entries []listEntry, withType bool) {
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].popularity > entries[j].popularity })
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	const per = 20
	total := (len(entries) + per - 1) / per
	res := []map[string]any{}
	for i := (page - 1) * per; i < len(entries) && i < page*per; i++ {
		res = append(res, s.entryJSON(entries[i], withType))
	}
	writeJSON(w, map[string]any{"page": page, "total_pages": max(total, 1), "total_results": len(entries), "results": res})
}

func movieEntries(keep func(*Movie) bool, score func(*Movie) float64) []listEntry {
	var out []listEntry
	for i := range Movies {
		if keep(&Movies[i]) {
			out = append(out, listEntry{movie: &Movies[i], popularity: score(&Movies[i])})
		}
	}
	return out
}

func showEntries(score func(*Show) float64) []listEntry {
	var out []listEntry
	for i := range Shows {
		out = append(out, listEntry{show: &Shows[i], popularity: score(&Shows[i])})
	}
	return out
}

// discover answers the list endpoints; ok is false for other paths.
func (s *Server) discover(w http.ResponseWriter, path string, q url.Values) bool {
	released := func(m *Movie) bool { return m.Date < "2090" }
	all := func(*Movie) bool { return true }
	pop := func(m *Movie) float64 { return m.Popularity }
	rated := func(m *Movie) float64 { return m.Rating }
	showPop := func(sh *Show) float64 { return sh.Popularity }
	showRated := func(sh *Show) float64 { return sh.Rating }
	switch {
	case path == "/trending/all/week":
		s.list(w, q, append(movieEntries(released, pop), showEntries(showPop)...), true)
	case path == "/movie/popular":
		s.list(w, q, movieEntries(released, pop), false)
	case path == "/movie/top_rated":
		s.list(w, q, movieEntries(released, rated), false)
	case path == "/movie/upcoming":
		s.list(w, q, movieEntries(func(m *Movie) bool { return m.Date >= "2024" }, pop), false)
	case path == "/tv/popular", path == "/tv/on_the_air":
		s.list(w, q, showEntries(showPop), false)
	case path == "/tv/top_rated":
		s.list(w, q, showEntries(showRated), false)
	case path == "/search/multi":
		query := q.Get("query")
		var entries []listEntry
		for _, e := range movieEntries(all, pop) {
			if matches(query, e.movie.Title, e.movie.OriginalTitle) {
				entries = append(entries, e)
			}
		}
		for _, e := range showEntries(showPop) {
			if matches(query, e.show.Name, e.show.OriginalName) {
				entries = append(entries, e)
			}
		}
		s.list(w, q, entries, true)
	case strings.HasSuffix(path, "/recommendations"):
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if len(parts) != 3 {
			return false
		}
		id, _ := strconv.Atoi(parts[1])
		var entries []listEntry
		if parts[0] == "movie" {
			entries = movieEntries(func(m *Movie) bool { return m.ID != id && released(m) }, pop)
		} else {
			for _, e := range showEntries(showPop) {
				if e.show.ID != id {
					entries = append(entries, e)
				}
			}
		}
		if len(entries) > 6 {
			sort.SliceStable(entries, func(i, j int) bool { return entries[i].popularity > entries[j].popularity })
			entries = entries[:6]
		}
		s.list(w, q, entries, false)
	default:
		return false
	}
	return true
}

// ── OMDb and fanart.tv ───────────────────────────────────────────────────

// Ratings the stand-in OMDb knows, by IMDb id.
var omdbRatings = map[string][3]string{
	"tt0078748": {"8.5/10", "98%", "89/100"},
	"tt0133093": {"8.7/10", "83%", "73/100"},
	"tt0411008": {"8.3/10", "", ""},
	"tt0816692": {"8.7/10", "73%", "74/100"},
}

// omdb answers like omdbapi.com under /omdb/.
func (s *Server) omdb(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if s.Key != "" && q.Get("apikey") != s.Key {
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(w, map[string]any{"Response": "False", "Error": "Invalid API key!"})
		return
	}
	rt, ok := omdbRatings[q.Get("i")]
	if !ok {
		writeJSON(w, map[string]any{"Response": "False", "Error": "Incorrect IMDb ID."})
		return
	}
	ratings := []map[string]string{{"Source": "Internet Movie Database", "Value": rt[0]}}
	if rt[1] != "" {
		ratings = append(ratings, map[string]string{"Source": "Rotten Tomatoes", "Value": rt[1]})
	}
	if rt[2] != "" {
		ratings = append(ratings, map[string]string{"Source": "Metacritic", "Value": rt[2]})
	}
	writeJSON(w, map[string]any{"Response": "True", "imdbID": q.Get("i"), "imdbVotes": "1,234,567", "Ratings": ratings})
}

// fanart answers like webservice.fanart.tv/v3 under /fanart/v3/. Every
// movie and show the stand-in TMDb knows has a logo, a banner and a
// landscape thumb.
func (s *Server) fanart(w http.ResponseWriter, r *http.Request) {
	if s.Key != "" && r.URL.Query().Get("api_key") != s.Key {
		http.Error(w, `{"status":"error","error message":"Not authorised"}`, http.StatusUnauthorized)
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/fanart/v3"), "/"), "/")
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	id, _ := strconv.Atoi(parts[1])
	img := func(name string) []map[string]string {
		return []map[string]string{{"id": "1", "url": s.ImageBase + "/" + name, "lang": "en", "likes": "3"}}
	}
	switch parts[0] {
	case "movies":
		for _, m := range Movies {
			if m.ID == id {
				writeJSON(w, map[string]any{"name": m.Title, "tmdb_id": strconv.Itoa(id),
					"hdmovielogo": img(fmt.Sprintf("logo-fanart-%d.jpg", id)), "moviebanner": img(fmt.Sprintf("banner-%d.jpg", id)),
					"moviethumb": img(fmt.Sprintf("thumb-%d.jpg", id))})
				return
			}
		}
	case "music":
		for _, a := range Artists {
			if a.ID == parts[1] {
				writeJSON(w, map[string]any{"name": a.Name, "mbid_id": a.ID,
					"artistthumb": img("person-artist-" + a.ID[:8] + ".jpg"), "artistbackground": img("backdrop-artist-" + a.ID[:8] + ".jpg"),
					"hdmusiclogo": img("logo-artist-" + a.ID[:8] + ".jpg")})
				return
			}
		}
	case "tv":
		for _, sh := range Shows {
			if sh.TVDB != 0 && sh.TVDB == id {
				writeJSON(w, map[string]any{"name": sh.Name, "thetvdb_id": strconv.Itoa(id),
					"hdtvlogo": img(fmt.Sprintf("logo-fanart-tv-%d.jpg", id)), "tvbanner": img(fmt.Sprintf("banner-tv-%d.jpg", id))})
				return
			}
		}
	}
	http.Error(w, `{"status":"error","error message":"Not found"}`, http.StatusNotFound)
}
