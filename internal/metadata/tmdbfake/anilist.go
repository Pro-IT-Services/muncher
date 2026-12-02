package tmdbfake

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// AniListEntry is an anime in the stand-in's AniList catalogue.
type AniListEntry struct {
	ID         int
	MalID      int
	Format     string // TV, MOVIE, ONA …
	Romaji     string
	English    string
	Native     string
	Synonyms   []string
	Year       int
	Episodes   int
	Duration   int
	Score      int
	Adult      bool
	Studio     string
	Genres     []string
	Overview   string
	Sequel     int // id of the next season, 0 when none
	Director   string
	Characters [][2]string // character, Japanese voice actor
	Streaming  []string    // "Episode 1 - Title" as AniList lists them
}

// AniListCatalogue is the stand-in's anime: a series with a second season,
// films, and a series named only in romaji by fansub releases.
var AniListCatalogue = []AniListEntry{
	{ID: 154587, MalID: 52991, Format: "TV", Romaji: "Sousou no Frieren", English: "Frieren: Beyond Journey's End", Native: "葬送のフリーレン",
		Synonyms: []string{"Frieren"}, Year: 2023, Episodes: 28, Duration: 24, Score: 91, Studio: "MADHOUSE",
		Genres: []string{"Adventure", "Drama", "Fantasy"}, Sequel: 182255, Director: "Keiichirou Saitou",
		Overview:   "The adventure is over but life goes on for an elf mage just beginning to learn what living is all about.<br><br>(Source: Crunchyroll)",
		Characters: [][2]string{{"Frieren", "Atsumi Tanezaki"}, {"Fern", "Kana Ichinose"}},
		Streaming:  []string{"Episode 1 - The Journey's End", "Episode 2 - It Didn't Have to Be Magic..."}},
	{ID: 182255, Format: "TV", Romaji: "Sousou no Frieren 2nd Season", English: "Frieren: Beyond Journey's End Season 2", Year: 2026,
		Episodes: 12, Duration: 24, Score: 88, Studio: "MADHOUSE", Genres: []string{"Adventure", "Drama", "Fantasy"},
		Overview: "The second season of Frieren."},
	{ID: 20, MalID: 20, Format: "TV", Romaji: "NARUTO", English: "Naruto", Native: "ナルト", Year: 2002, Episodes: 220, Duration: 23,
		Score: 79, Studio: "Studio Pierrot", Genres: []string{"Action", "Adventure"}, Overview: "Naruto Uzumaki wants to be the best ninja in the land."},
	{ID: 442, Format: "MOVIE", Romaji: "Naruto Movie 1: Dai Katsugeki!! Yuki Hime Shinobu Houjou Dattebayo!",
		English: "Naruto the Movie: Ninja Clash in the Land of Snow", Synonyms: []string{"Naruto the Movie"}, Year: 2004,
		Duration: 82, Score: 68, Studio: "Studio Pierrot", Genres: []string{"Action"}, Overview: "Naruto takes on a mission to protect an actress."},
	{ID: 21519, MalID: 32281, Format: "MOVIE", Romaji: "Kimi no Na wa.", English: "Your Name.", Native: "君の名は。", Year: 2016,
		Duration: 107, Score: 85, Studio: "CoMix Wave Films", Genres: []string{"Drama", "Romance", "Supernatural"},
		Overview: "Two strangers find themselves linked in a bizarre way."},
	{ID: 199, MalID: 199, Format: "MOVIE", Romaji: "Sen to Chihiro no Kamikakushi", English: "Spirited Away", Native: "千と千尋の神隠し",
		Year: 2001, Duration: 125, Score: 86, Studio: "Studio Ghibli", Genres: []string{"Adventure", "Fantasy"},
		Overview: "Chihiro wanders into a world of spirits."},
	{ID: 171018, Format: "TV", Romaji: "Dandadan", English: "DAN DA DAN", Native: "ダンダダン", Year: 2024, Episodes: 12, Duration: 24,
		Score: 84, Studio: "Science SARU", Genres: []string{"Action", "Comedy", "Supernatural"}, Overview: "A girl and a boy chase ghosts and aliens."},
}

func aniListByID(id int) *AniListEntry {
	for i := range AniListCatalogue {
		if AniListCatalogue[i].ID == id {
			return &AniListCatalogue[i]
		}
	}
	return nil
}

func date(y int) map[string]any { return map[string]any{"year": y, "month": 1, "day": 10} }

func (s *Server) aniListJSON(e *AniListEntry, full bool) map[string]any {
	title := map[string]any{"romaji": e.Romaji, "english": nil, "native": e.Native}
	if e.English != "" {
		title["english"] = e.English
	}
	img := func(name string) string { return s.ImageBase + "/" + name }
	m := map[string]any{
		"id": e.ID, "format": e.Format, "popularity": 50000 + e.Score*1000, "synonyms": e.Synonyms, "title": title,
		"startDate": date(e.Year), "description": e.Overview,
		"coverImage": map[string]any{"large": img("al-cover-" + strconv.Itoa(e.ID) + ".jpg")},
	}
	if !full {
		return m
	}
	if e.MalID > 0 {
		m["idMal"] = e.MalID
	}
	m["status"], m["episodes"], m["duration"], m["isAdult"] = "FINISHED", e.Episodes, e.Duration, e.Adult
	m["averageScore"], m["countryOfOrigin"], m["genres"] = e.Score, "JP", e.Genres
	m["coverImage"] = map[string]any{"extraLarge": img("al-cover-" + strconv.Itoa(e.ID) + ".jpg")}
	m["bannerImage"] = img("banner-al-" + strconv.Itoa(e.ID) + ".jpg")
	m["studios"] = map[string]any{"nodes": []map[string]any{{"name": e.Studio, "isAnimationStudio": true}}}
	var rel []map[string]any
	if seq := aniListByID(e.Sequel); seq != nil {
		rel = append(rel, map[string]any{"relationType": "SEQUEL", "node": map[string]any{
			"id": seq.ID, "type": "ANIME", "format": seq.Format, "episodes": seq.Episodes, "startDate": date(seq.Year),
			"title": map[string]any{"romaji": seq.Romaji, "english": seq.English}}})
	}
	m["relations"] = map[string]any{"edges": rel}
	var staff []map[string]any
	if e.Director != "" {
		staff = append(staff, map[string]any{"role": "Director", "node": map[string]any{"id": 1,
			"name": map[string]any{"full": e.Director}, "image": map[string]any{"large": img("person-al-director.jpg")}}})
	}
	m["staff"] = map[string]any{"edges": staff}
	var chars []map[string]any
	for i, c := range e.Characters {
		chars = append(chars, map[string]any{"role": "MAIN", "node": map[string]any{"name": map[string]any{"full": c[0]}},
			"voiceActors": []map[string]any{{"id": 100 + i, "name": map[string]any{"full": c[1]},
				"image": map[string]any{"large": img("person-al-" + strconv.Itoa(100+i) + ".jpg")}}}})
	}
	m["characters"] = map[string]any{"edges": chars}
	var eps []map[string]any
	for _, t := range e.Streaming {
		eps = append(eps, map[string]any{"title": t})
	}
	m["streamingEpisodes"] = eps
	return m
}

// aniList answers AniList's GraphQL API for the two queries Muncher sends:
// a search ("Page") and one entry by id ("Media").
func (s *Server) aniList(w http.ResponseWriter, r *http.Request) {
	s.AniListRequests.Add(1)
	var req struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil {
		http.Error(w, `{"errors":[{"message":"bad request","status":400}]}`, http.StatusBadRequest)
		return
	}
	if strings.Contains(req.Query, "Page(") {
		search, _ := req.Variables["search"].(string)
		formats := map[string]bool{}
		if fs, ok := req.Variables["formats"].([]any); ok {
			for _, f := range fs {
				formats[f.(string)] = true
			}
		}
		media := []map[string]any{}
		for i := range AniListCatalogue {
			e := &AniListCatalogue[i]
			if len(formats) > 0 && !formats[e.Format] {
				continue
			}
			if matches(search, append([]string{e.Romaji, e.English}, e.Synonyms...)...) {
				media = append(media, s.aniListJSON(e, false))
			}
		}
		writeJSON(w, map[string]any{"data": map[string]any{"Page": map[string]any{"media": media}}})
		return
	}
	id, _ := req.Variables["id"].(float64)
	e := aniListByID(int(id))
	if e == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"data":{"Media":null},"errors":[{"message":"Not Found.","status":404}]}`))
		return
	}
	writeJSON(w, map[string]any{"data": map[string]any{"Media": s.aniListJSON(e, true)}})
}
