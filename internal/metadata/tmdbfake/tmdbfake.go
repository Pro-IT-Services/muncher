// Package tmdbfake is a stand-in for the TMDb API, used by tests and for
// local development without an API key. It serves a small built-in catalogue
// (including deliberately confusing titles: remakes, number titles, foreign
// originals) and generates placeholder JPEG artwork.
package tmdbfake

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"

	"muncher/internal/library/naming"
)

// Movie is a catalogue entry.
type Movie struct {
	ID            int
	IMDb          string
	Title         string
	OriginalTitle string
	Date          string
	Overview      string
	Tagline       string
	Runtime       int
	Genres        []string
	Rating        float64
	Popularity    float64
	Language      string
	Cert          string
	Collection    *Collection
	Cast          []Credit
	Directors     []Credit
}

// Collection is a film series.
type Collection struct {
	ID   int
	Name string
}

// Credit is a person.
type Credit struct {
	ID        int
	Name      string
	Character string
}

// Show is a TV catalogue entry.
type Show struct {
	ID           int
	IMDb         string
	TVDB         int
	Name         string
	OriginalName string
	Date         string
	Overview     string
	Genres       []string
	Networks     []string
	Countries    []string
	Rating       float64
	Popularity   float64
	Status       string
	Cert         string
	Creators     []Credit
	Cast         []Credit
	Seasons      map[int][]Episode // season number → episodes
}

// Episode is one episode.
type Episode struct {
	Number   int
	Name     string
	Overview string
	Date     string
	Runtime  int
}

var alienCollection = &Collection{ID: 8091, Name: "Alien Collection"}

// Movies is the built-in movie catalogue.
var Movies = []Movie{
	{ID: 348, IMDb: "tt0078748", Title: "Alien", Date: "1979-05-25", Runtime: 117, Genres: []string{"Horror", "Science Fiction"},
		Rating: 8.2, Popularity: 60, Cert: "R", Overview: "During its return to the earth, commercial spaceship Nostromo intercepts a distress signal.",
		Tagline: "In space no one can hear you scream.", Collection: alienCollection,
		Cast: []Credit{{10205, "Sigourney Weaver", "Ellen Ripley"}, {4139, "Tom Skerritt", "Dallas"}}, Directors: []Credit{{578, "Ridley Scott", ""}}},
	{ID: 679, Title: "Aliens", Date: "1986-07-18", Runtime: 137, Genres: []string{"Action", "Science Fiction"}, Rating: 7.9, Popularity: 45,
		Collection: alienCollection, Cast: []Credit{{10205, "Sigourney Weaver", "Ellen Ripley"}}, Directors: []Credit{{2710, "James Cameron", ""}}},
	{ID: 530915, Title: "1917", Date: "2019-12-25", Runtime: 119, Genres: []string{"War", "History"}, Rating: 8.0, Popularity: 50, Cert: "R",
		Overview: "Two young British soldiers must deliver a message.", Directors: []Credit{{39, "Sam Mendes", ""}}},
	{ID: 329865, Title: "Arrival", Date: "2016-11-10", Runtime: 116, Genres: []string{"Drama", "Science Fiction"}, Rating: 7.6, Popularity: 40,
		Overview: "Taking place after alien crafts land around the world, an expert linguist is recruited.", Cast: []Credit{{9273, "Amy Adams", "Louise Banks"}}},
	{ID: 10378, Title: "Big Buck Fun", Date: "2008-05-30", Runtime: 10, Genres: []string{"Animation", "Comedy"}, Rating: 6.5, Popularity: 5,
		Overview: "A large and lovable rabbit deals with three tiny bullies."},
	{ID: 693134, Title: "Dune: Part Two", Date: "2024-02-27", Runtime: 167, Genres: []string{"Science Fiction", "Adventure"}, Rating: 8.2,
		Popularity: 300, Cert: "PG-13", Overview: "Paul Atreides unites with Chani and the Fremen."},
	{ID: 438631, Title: "Dune", Date: "2021-09-15", Runtime: 155, Genres: []string{"Science Fiction"}, Rating: 7.8, Popularity: 120},
	{ID: 841, Title: "Dune", Date: "1984-12-14", Runtime: 137, Genres: []string{"Science Fiction"}, Rating: 6.3, Popularity: 25},
	{ID: 949, Title: "Heat", Date: "1995-12-15", Runtime: 170, Genres: []string{"Crime", "Drama", "Action"}, Rating: 7.9, Popularity: 40,
		Overview: "Obsessive master thief Neil McCauley leads a top-notch crew.", Cast: []Credit{{1158, "Al Pacino", "Lt. Vincent Hanna"}, {380, "Robert De Niro", "Neil McCauley"}}},
	{ID: 35683, Title: "Heat", Date: "1986-03-14", Runtime: 101, Genres: []string{"Action"}, Rating: 5.4, Popularity: 6},
	{ID: 603, IMDb: "tt0133093", Title: "The Matrix", Date: "1999-03-31", Runtime: 136, Genres: []string{"Action", "Science Fiction"},
		Rating: 8.2, Popularity: 90},
	{ID: 194, Title: "Amélie", OriginalTitle: "Le Fabuleux Destin d'Amélie Poulain", Date: "2001-04-25", Runtime: 122,
		Genres: []string{"Comedy", "Romance"}, Rating: 7.9, Popularity: 30, Language: "fr"},
	{ID: 78, Title: "Blade Runner", Date: "1982-06-25", Runtime: 117, Genres: []string{"Science Fiction", "Drama"}, Rating: 7.9, Popularity: 50},
	{ID: 335984, Title: "Blade Runner 2049", Date: "2017-10-04", Runtime: 164, Genres: []string{"Science Fiction", "Drama"}, Rating: 7.6, Popularity: 45},
	{ID: 948, Title: "Halloween", Date: "1978-10-24", Runtime: 91, Genres: []string{"Horror"}, Rating: 7.5, Popularity: 30},
	{ID: 424139, Title: "Halloween", Date: "2018-10-18", Runtime: 106, Genres: []string{"Horror"}, Rating: 6.5, Popularity: 32},
	{ID: 2082, Title: "Halloween", Date: "2007-08-31", Runtime: 109, Genres: []string{"Horror"}, Rating: 6.2, Popularity: 18},
	{ID: 807, Title: "Se7en", Date: "1995-09-22", Runtime: 127, Genres: []string{"Crime", "Mystery"}, Rating: 8.4, Popularity: 55},
	{ID: 634649, Title: "Spider-Man: No Way Home", Date: "2021-12-15", Runtime: 148, Genres: []string{"Action"}, Rating: 7.9, Popularity: 150},
	{ID: 82695, Title: "Les Misérables", Date: "2012-12-18", Runtime: 158, Genres: []string{"Drama", "Music"}, Rating: 7.2, Popularity: 25},
	{ID: 13, Title: "Forrest Gump", Date: "1994-06-23", Runtime: 142, Genres: []string{"Comedy", "Drama", "Romance"}, Rating: 8.5, Popularity: 70},
	{ID: 680, Title: "Pulp Fiction", Date: "1994-09-10", Runtime: 154, Genres: []string{"Thriller", "Crime"}, Rating: 8.5, Popularity: 60},
}

// Shows is the built-in TV catalogue.
var Shows = []Show{
	{ID: 4607, IMDb: "tt0411008", TVDB: 73739, Name: "Lost", Date: "2004-09-22", Genres: []string{"Mystery", "Drama"}, Networks: []string{"ABC"},
		Countries: []string{"US"}, Rating: 7.9, Popularity: 60, Status: "Ended", Cert: "TV-14",
		Overview: "Stripped of everything, the survivors of a horrific plane crash must work together.",
		Creators: []Credit{{15344, "J. J. Abrams", ""}}, Cast: []Credit{{1234, "Matthew Fox", "Jack Shephard"}, {1235, "Evangeline Lilly", "Kate Austen"}},
		Seasons: map[int][]Episode{
			0: {{1, "The Journey", "A look back.", "2005-04-27", 42}},
			1: {{1, "Pilot (1)", "Survivors of a plane crash…", "2004-09-22", 42}, {2, "Pilot (2)", "The survivors…", "2004-09-29", 42},
				{3, "Tabula Rasa", "Jack and Hurley discover…", "2004-10-06", 42}},
			2: {{1, "Man of Science, Man of Faith", "Locke opens the hatch.", "2005-09-21", 43}},
		}},
	{ID: 95396, Name: "Severance", Date: "2022-02-17", Genres: []string{"Drama", "Mystery"}, Networks: []string{"Apple TV+"}, Countries: []string{"US"},
		Rating: 8.4, Popularity: 80, Status: "Returning Series", Overview: "Mark leads a team of office workers…",
		Seasons: map[int][]Episode{1: {{1, "Good News About Hell", "", "2022-02-17", 57}, {2, "Half Loop", "", "2022-02-17", 53}}}},
	{ID: 2316, Name: "The Office", Date: "2005-03-24", Countries: []string{"US"}, Genres: []string{"Comedy"}, Rating: 8.6, Popularity: 200,
		Seasons: map[int][]Episode{2: {{1, "The Dundies", "", "2005-09-20", 22}}}},
	{ID: 2996, Name: "The Office", Date: "2001-07-09", Countries: []string{"GB"}, Genres: []string{"Comedy"}, Rating: 7.9, Popularity: 30,
		Seasons: map[int][]Episode{1: {{1, "Downsize", "", "2001-07-09", 30}}}},
	{ID: 57243, Name: "Doctor Who", Date: "2005-03-26", Countries: []string{"GB"}, Genres: []string{"Sci-Fi & Fantasy"}, Rating: 7.4, Popularity: 90,
		Seasons: map[int][]Episode{1: {{1, "Rose", "", "2005-03-26", 45}}}},
	{ID: 121, Name: "Doctor Who", Date: "1963-11-23", Countries: []string{"GB"}, Genres: []string{"Sci-Fi & Fantasy"}, Rating: 7.6, Popularity: 40},
	{ID: 1396, Name: "Breaking Bad", Date: "2008-01-20", Countries: []string{"US"}, Genres: []string{"Drama", "Crime"}, Rating: 8.9, Popularity: 300,
		Seasons: map[int][]Episode{5: {{14, "Ozymandias", "Everyone copes with radically changed circumstances.", "2013-09-15", 48}}}},
}

// Server is the fake API.
type Server struct {
	Key       string // accepted API key ("" accepts any)
	ImageBase string // e.g. http://127.0.0.1:1234/img (for poster URLs it hands out)
	Requests  atomic.Int64
	// RateLimitNext makes the next N requests answer 429 (to test retries).
	RateLimitNext atomic.Int64
	// AniListRequests counts requests to the AniList stand-in (/anilist).
	AniListRequests atomic.Int64
}

// ServeHTTP implements the API under /3/, images under /img/, and stand-ins
// for OMDb (/omdb/) and fanart.tv (/fanart/v3/).
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasPrefix(r.URL.Path, "/img/"):
		s.image(w, r)
		return
	case strings.HasPrefix(r.URL.Path, "/omdb"):
		s.omdb(w, r)
		return
	case strings.HasPrefix(r.URL.Path, "/fanart/"):
		s.fanart(w, r)
		return
	case strings.HasPrefix(r.URL.Path, "/mb/"):
		s.musicBrainz(w, r)
		return
	case strings.HasPrefix(r.URL.Path, "/caa/"):
		s.coverArt(w, r)
		return
	case r.URL.Path == "/anilist" || r.URL.Path == "/anilist/":
		s.aniList(w, r)
		return
	}
	s.Requests.Add(1)
	if s.RateLimitNext.Load() > 0 {
		s.RateLimitNext.Add(-1)
		w.Header().Set("Retry-After", "0")
		http.Error(w, `{"status_code":25}`, http.StatusTooManyRequests)
		return
	}
	if s.Key != "" {
		got := r.URL.Query().Get("api_key")
		if b, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			got = b
		}
		if got != s.Key {
			http.Error(w, `{"status_code":7,"status_message":"Invalid API key"}`, http.StatusUnauthorized)
			return
		}
	}
	path := strings.TrimPrefix(r.URL.Path, "/3")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	q := r.URL.Query()
	switch {
	case path == "/configuration":
		writeJSON(w, map[string]any{"images": map[string]any{"secure_base_url": s.ImageBase + "/"}})
	case path == "/search/movie":
		s.searchMovies(w, q.Get("query"), q.Get("year"))
	case path == "/search/tv":
		s.searchShows(w, q.Get("query"), q.Get("first_air_date_year"))
	case path == "/genre/movie/list", path == "/genre/tv/list":
		writeJSON(w, genreList(parts[1], q.Get("language")))
	case s.discover(w, path, q):
	case len(parts) == 2 && parts[0] == "movie":
		s.movie(w, parts[1])
	case len(parts) == 2 && parts[0] == "tv":
		s.show(w, parts[1])
	case len(parts) == 4 && parts[0] == "tv" && parts[2] == "season":
		s.season(w, parts[1], parts[3], q.Get("language"))
	case len(parts) == 2 && parts[0] == "find":
		s.find(w, parts[1])
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// matches reports whether every query word starts a word of the title.
func matches(query string, titles ...string) bool {
	qw := strings.Fields(naming.Fold(query))
	if len(qw) == 0 {
		return false
	}
	for _, t := range titles {
		tw := strings.Fields(naming.Fold(t))
		ok := true
		for _, q := range qw {
			found := false
			for _, w := range tw {
				if strings.HasPrefix(w, q) || q == strings.ReplaceAll(w, "7", "v") {
					found = true
					break
				}
			}
			if !found {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func (s *Server) poster(kind string, id int) string { return fmt.Sprintf("/%s-%d.jpg", kind, id) }

func (s *Server) searchMovies(w http.ResponseWriter, query, year string) {
	res := []map[string]any{}
	for _, m := range Movies {
		// Real TMDb also matches "Seven" to "Se7en" through alternative titles.
		alt := strings.ReplaceAll(m.Title, "7", "v")
		if !matches(query, m.Title, m.OriginalTitle, alt) || (year != "" && !strings.HasPrefix(m.Date, year)) {
			continue
		}
		res = append(res, map[string]any{"id": m.ID, "title": m.Title, "original_title": firstOr(m.OriginalTitle, m.Title),
			"release_date": m.Date, "overview": m.Overview, "popularity": m.Popularity, "poster_path": s.poster("poster", m.ID)})
	}
	writeJSON(w, map[string]any{"results": res})
}

func (s *Server) searchShows(w http.ResponseWriter, query, year string) {
	res := []map[string]any{}
	for _, sh := range Shows {
		if !matches(query, sh.Name, sh.OriginalName) || (year != "" && !strings.HasPrefix(sh.Date, year)) {
			continue
		}
		res = append(res, map[string]any{"id": sh.ID, "name": sh.Name, "original_name": firstOr(sh.OriginalName, sh.Name),
			"first_air_date": sh.Date, "overview": sh.Overview, "popularity": sh.Popularity, "origin_country": sh.Countries,
			"poster_path": s.poster("tvposter", sh.ID)})
	}
	writeJSON(w, map[string]any{"results": res})
}

func firstOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func credits(cast, crew []Credit, job string) map[string]any {
	c := []map[string]any{}
	for i, p := range cast {
		c = append(c, map[string]any{"id": p.ID, "name": p.Name, "character": p.Character, "order": i, "profile_path": fmt.Sprintf("/person-%d.jpg", p.ID)})
	}
	cr := []map[string]any{}
	for _, p := range crew {
		cr = append(cr, map[string]any{"id": p.ID, "name": p.Name, "job": job, "department": "Directing", "profile_path": fmt.Sprintf("/person-%d.jpg", p.ID)})
	}
	return map[string]any{"cast": c, "crew": cr}
}

func genres(gs []string) []map[string]any {
	out := []map[string]any{}
	for i, g := range gs {
		out = append(out, map[string]any{"id": i + 1, "name": g})
	}
	return out
}

func (s *Server) movie(w http.ResponseWriter, idStr string) {
	id, _ := strconv.Atoi(idStr)
	for _, m := range Movies {
		if m.ID != id {
			continue
		}
		out := map[string]any{
			"id": m.ID, "imdb_id": m.IMDb, "title": m.Title, "original_title": firstOr(m.OriginalTitle, m.Title),
			"overview": m.Overview, "tagline": m.Tagline, "release_date": m.Date, "runtime": m.Runtime, "genres": genres(m.Genres),
			"vote_average": m.Rating, "original_language": firstOr(m.Language, "en"), "status": "Released",
			"poster_path": s.poster("poster", m.ID), "backdrop_path": s.poster("backdrop", m.ID),
			"production_companies": []map[string]any{{"id": 1, "name": "Fake Studios"}},
			"credits":              credits(m.Cast, m.Directors, "Director"),
			"release_dates": map[string]any{"results": []map[string]any{{"iso_3166_1": "US", "release_dates": []map[string]any{
				{"certification": m.Cert, "type": 3}}}}},
			"images": map[string]any{
				"posters":   []map[string]any{{"file_path": s.poster("poster", m.ID), "iso_639_1": "en", "width": 780, "height": 1170, "vote_average": 5.5}},
				"backdrops": []map[string]any{{"file_path": s.poster("backdrop", m.ID), "iso_639_1": nil, "width": 1280, "height": 720, "vote_average": 5.3}},
				"logos":     []map[string]any{{"file_path": s.poster("logo", m.ID), "iso_639_1": "en", "width": 500, "height": 200, "vote_average": 5}},
			},
		}
		out["translations"] = translationsJSON(movieTranslations[m.ID], false)
		if m.Collection != nil {
			out["belongs_to_collection"] = map[string]any{"id": m.Collection.ID, "name": m.Collection.Name,
				"poster_path": s.poster("collection", m.Collection.ID), "backdrop_path": s.poster("colbackdrop", m.Collection.ID)}
		}
		writeJSON(w, out)
		return
	}
	http.Error(w, `{"status_code":34}`, http.StatusNotFound)
}

func (s *Server) show(w http.ResponseWriter, idStr string) {
	id, _ := strconv.Atoi(idStr)
	for _, sh := range Shows {
		if sh.ID != id {
			continue
		}
		seasons := []map[string]any{}
		for n := 0; n < 50; n++ {
			if eps, ok := sh.Seasons[n]; ok {
				name := "Season " + strconv.Itoa(n)
				if n == 0 {
					name = "Specials"
				}
				seasons = append(seasons, map[string]any{"season_number": n, "name": name, "episode_count": len(eps),
					"poster_path": fmt.Sprintf("/season-%d-%d.jpg", sh.ID, n)})
			}
		}
		networks := []map[string]any{}
		for i, n := range sh.Networks {
			networks = append(networks, map[string]any{"id": i + 1, "name": n})
		}
		creators := []map[string]any{}
		for _, c := range sh.Creators {
			creators = append(creators, map[string]any{"id": c.ID, "name": c.Name, "profile_path": fmt.Sprintf("/person-%d.jpg", c.ID)})
		}
		writeJSON(w, map[string]any{
			"id": sh.ID, "name": sh.Name, "original_name": firstOr(sh.OriginalName, sh.Name), "overview": sh.Overview,
			"first_air_date": sh.Date, "episode_run_time": []int{45}, "genres": genres(sh.Genres), "networks": networks,
			"origin_country": sh.Countries, "vote_average": sh.Rating, "original_language": "en", "status": sh.Status,
			"poster_path": s.poster("tvposter", sh.ID), "backdrop_path": s.poster("tvbackdrop", sh.ID),
			"created_by": creators, "seasons": seasons, "credits": credits(sh.Cast, nil, ""),
			"content_ratings": map[string]any{"results": []map[string]any{{"iso_3166_1": "US", "rating": sh.Cert}}},
			"external_ids":    map[string]any{"imdb_id": sh.IMDb, "tvdb_id": sh.TVDB},
			"images":          map[string]any{"posters": []any{}, "backdrops": []any{}, "logos": []any{}},
			"translations":    translationsJSON(showTranslations[sh.ID], true),
		})
		return
	}
	http.Error(w, `{"status_code":34}`, http.StatusNotFound)
}

func (s *Server) season(w http.ResponseWriter, showStr, numStr, language string) {
	id, _ := strconv.Atoi(showStr)
	n, _ := strconv.Atoi(numStr)
	for _, sh := range Shows {
		if sh.ID != id {
			continue
		}
		eps, ok := sh.Seasons[n]
		if !ok {
			break
		}
		list := []map[string]any{}
		for _, e := range eps {
			name := e.Name
			if tn, ok := episodeName(sh.ID, n, e.Number, language); ok {
				name = tn
			}
			list = append(list, map[string]any{"season_number": n, "episode_number": e.Number, "name": name,
				"overview": e.Overview, "air_date": e.Date, "runtime": e.Runtime, "vote_average": 7.5,
				"still_path": fmt.Sprintf("/still-%d-%d-%d.jpg", sh.ID, n, e.Number)})
		}
		name := "Season " + strconv.Itoa(n)
		if n == 0 {
			name = "Specials"
		}
		writeJSON(w, map[string]any{"season_number": n, "name": name, "episodes": list,
			"poster_path": fmt.Sprintf("/season-%d-%d.jpg", sh.ID, n)})
		return
	}
	http.Error(w, `{"status_code":34}`, http.StatusNotFound)
}

func (s *Server) find(w http.ResponseWriter, imdb string) {
	movies, shows := []map[string]any{}, []map[string]any{}
	for _, m := range Movies {
		if m.IMDb == imdb {
			movies = append(movies, map[string]any{"id": m.ID, "title": m.Title})
		}
	}
	for _, sh := range Shows {
		if sh.IMDb == imdb {
			shows = append(shows, map[string]any{"id": sh.ID, "name": sh.Name})
		}
	}
	writeJSON(w, map[string]any{"movie_results": movies, "tv_results": shows})
}

// image draws a placeholder: a two-colour gradient keyed on the file name,
// shaped like the kind of image requested.
func (s *Server) image(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	wd, ht := 300, 450
	switch {
	case strings.Contains(name, "backdrop"), strings.HasPrefix(name, "still"):
		wd, ht = 480, 270
	case strings.HasPrefix(name, "logo"):
		wd, ht = 400, 160
	case strings.HasPrefix(name, "banner"):
		wd, ht = 500, 92
	case strings.HasPrefix(name, "thumb"):
		wd, ht = 500, 281
	case strings.HasPrefix(name, "person"):
		wd, ht = 185, 278
	}
	h := fnv.New32a()
	h.Write([]byte(name))
	sum := h.Sum32()
	c1 := color.RGBA{uint8(sum), uint8(sum >> 8), uint8(sum >> 16), 255}
	c2 := color.RGBA{uint8(sum >> 16), uint8(sum >> 24), uint8(sum), 255}
	img := image.NewRGBA(image.Rect(0, 0, wd, ht))
	for y := 0; y < ht; y++ {
		t := float64(y) / float64(ht)
		c := color.RGBA{
			uint8(float64(c1.R)*(1-t) + float64(c2.R)*t),
			uint8(float64(c1.G)*(1-t) + float64(c2.G)*t),
			uint8(float64(c1.B)*(1-t) + float64(c2.B)*t), 255}
		for x := 0; x < wd; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70})
	w.Header().Set("Content-Type", "image/jpeg")
	_, _ = w.Write(buf.Bytes())
}
