package metadata

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muncher/internal/library/naming"
	"muncher/internal/metadata/tmdbfake"
)

// fakeTMDb starts the stand-in API and points the client at it.
func fakeTMDb(t *testing.T) (*TMDb, *tmdbfake.Server) {
	t.Helper()
	fake := &tmdbfake.Server{Key: "test-key"}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	fake.ImageBase = srv.URL + "/img"
	t.Setenv("MUNCHER_TMDB_URL", srv.URL+"/3")
	t.Setenv("MUNCHER_TMDB_IMAGE_URL", srv.URL+"/img")
	return NewTMDb("test-key", "en-US", "US"), fake
}

var bg = context.Background()

// TestMatchCorpus runs real-world file names through the filename parser and
// the matcher. Every entry must resolve to the right title, or stay
// unmatched where a guess would be unsafe.
func TestMatchCorpus(t *testing.T) {
	client, _ := fakeTMDb(t)
	movies := []struct {
		rel  string
		want string // TMDb id, "" = must stay unmatched
	}{
		{"Alien (1979)/Alien (1979).mkv", "348"},
		{"Aliens.1986.Special.Edition.1080p.mkv", "679"},
		{"1917 (2019)/1917 (2019).mp4", "530915"},
		{"Arrival.2016.1080p.BluRay.x264-GRP.mkv", "329865"},
		{"Big Buck Fun (2008)/Big Buck Fun (2008).mp4", "10378"},
		{"Dune Part Two (2024)/Dune Part Two (2024) - 4K.mkv", "693134"}, // colon missing in the file name
		{"Dune.2021.2160p.mkv", "438631"},                                // remake: year decides
		{"Dune (1984).avi", "841"},
		{"Heat (1995)/Heat (1995) - cd1.mp4", "949"},
		{"Heat.1986.DVDRip.avi", "35683"},
		{"The.Matrix.1999.REMASTERED.1080p.mkv", "603"},
		{"Matrix (1999).mkv", "603"},                              // article dropped
		{"Amelie (2001).mkv", "194"},                              // no accent in the file name
		{"Le Fabuleux Destin d'Amélie Poulain (2001).mkv", "194"}, // original title
		{"Blade Runner (1982).mkv", "78"},
		{"Blade.Runner.2049.2017.mkv", "335984"},
		{"Halloween (2018).mkv", "424139"},
		{"Halloween.mkv", ""}, // three films, no year: do not guess
		{"Seven (1995).mkv", "807"},
		{"Spider-Man No Way Home (2021).mkv", "634649"},
		{"Les Miserables (2012).mkv", "82695"},
		{"Forrest Gump (1995).mkv", "13"}, // year off by one (festival release)
		{"Pulp Fiction.mkv", "680"},       // unique title, no year
		{"Old Divx Movie (1999).avi", ""}, // not in the catalogue
		{"Some Home Video.mp4", ""},
	}
	matched, wrong := 0, 0
	for _, c := range movies {
		m, ok := naming.ParseMovie(c.rel)
		if !ok {
			t.Fatalf("%q did not parse", c.rel)
		}
		got, err := FindMovie(bg, client, m.Title, m.Year)
		if err != nil {
			t.Fatal(err)
		}
		gotID := ""
		if got != nil {
			gotID = got.ID
		}
		if gotID != c.want {
			wrong++
			t.Errorf("%q (%q, %d): matched %q, want %q", c.rel, m.Title, m.Year, gotID, c.want)
		} else if gotID != "" {
			matched++
		}
	}
	shows := []struct {
		rel  string
		want string
	}{
		{"Lost (2004)/Season 01/Lost - S01E01.mkv", "4607"},
		{"Severance/Season 1/Severance - S01E01.mkv", "95396"},
		{"The Office (US)/S02/The Office (US) - s02e01.mkv", "2316"},
		{"Doctor.Who.2005.S01E01.Rose.mkv", "57243"},
		{"Breaking.Bad.S05E14.Ozymandias.1080p.mkv", "1396"},
		{"Doctor Who/Season 1/Doctor Who - S01E01.mkv", ""}, // two shows, no year
	}
	for _, c := range shows {
		e, ok := naming.ParseEpisode(c.rel)
		if !ok {
			t.Fatalf("%q did not parse", c.rel)
		}
		got, err := FindShow(bg, client, e.ShowTitle, e.ShowYear)
		if err != nil {
			t.Fatal(err)
		}
		gotID := ""
		if got != nil {
			gotID = got.ID
		}
		if gotID != c.want {
			wrong++
			t.Errorf("show %q: matched %q, want %q", c.rel, gotID, c.want)
		}
	}
	t.Logf("corpus: %d movies matched correctly, %d wrong", matched, wrong)
}

func TestTMDbDetails(t *testing.T) {
	client, fake := fakeTMDb(t)
	m, err := client.Movie(bg, "348")
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "Alien" || m.Year != 1979 || m.RuntimeMin != 117 || m.ContentRating != "R" || m.IDs["imdb"] != "tt0078748" ||
		m.Collection == nil || m.Collection.Name != "Alien Collection" || len(m.Genres) != 2 {
		t.Fatalf("movie: %+v", m)
	}
	var director, actor bool
	for _, c := range m.Credits {
		director = director || (c.Role == "director" && c.Name == "Ridley Scott")
		actor = actor || (c.Role == "actor" && c.Character == "Ellen Ripley" && strings.HasPrefix(c.ProfileURL, "http"))
	}
	kinds := map[string]bool{}
	for _, im := range m.Images {
		kinds[im.Kind] = true
	}
	if !director || !actor || !kinds["poster"] || !kinds["backdrop"] || !kinds["logo"] {
		t.Fatalf("credits/images: %+v", m.Credits)
	}

	s, err := client.Show(bg, "4607")
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "Lost" || s.IDs["tvdb"] != "73739" || s.ContentRating != "TV-14" || len(s.Seasons) != 3 || s.Studios[0] != "ABC" {
		t.Fatalf("show: %+v", s)
	}
	season, err := client.Season(bg, "4607", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(season.Episodes) != 3 || season.Episodes[2].Title != "Tabula Rasa" || season.Episodes[0].StillURL == "" {
		t.Fatalf("season: %+v", season)
	}
	if id, err := client.FindByIMDb(bg, "tt0133093", "movie"); err != nil || id != "603" {
		t.Fatalf("find: %q %v", id, err)
	}

	// Rate limiting: 429s are retried.
	fake.RateLimitNext.Store(2)
	if _, err := client.Movie(bg, "603"); err != nil {
		t.Fatalf("after 429s: %v", err)
	}
	// A wrong key is reported as such, not retried forever.
	bad := NewTMDb("wrong", "en-US", "US")
	if err := bad.Check(bg); !errors.Is(err, ErrTMDbAuth) {
		t.Fatalf("bad key: %v", err)
	}
	if err := NewTMDb("", "en-US", "US").Check(bg); !errors.Is(err, ErrNoTMDbKey) {
		t.Fatalf("no key: %v", err)
	}
	// v4 tokens go in the Authorization header.
	fake.Key = "eyJhbGciOiJIUzI1NiJ9.test"
	if err := NewTMDb("eyJhbGciOiJIUzI1NiJ9.test", "en-US", "US").Check(bg); err != nil {
		t.Fatalf("bearer token: %v", err)
	}
}

func TestParseNFO(t *testing.T) {
	movie := `<?xml version="1.0" encoding="UTF-8" standalone="yes" ?>
<movie>
  <title>Alien</title>
  <originaltitle>Alien</originaltitle>
  <sorttitle>Alien 1</sorttitle>
  <year>1979</year>
  <plot>In space no one can hear you scream.</plot>
  <runtime>117</runtime>
  <mpaa>US:Rated R</mpaa>
  <ratings><rating name="imdb" max="10"><value>8.5</value></rating><rating name="themoviedb" default="true"><value>8.1</value></rating></ratings>
  <genre>Horror / Science Fiction</genre>
  <genre>horror</genre>
  <studio>20th Century Fox</studio>
  <director>Ridley Scott</director>
  <credits>Dan O'Bannon</credits>
  <set><name>Alien Collection</name><overview>Xenomorphs.</overview></set>
  <uniqueid type="imdb">tt0078748</uniqueid>
  <uniqueid type="tmdb" default="true">348</uniqueid>
  <actor><name>Sigourney Weaver</name><role>Ripley</role><order>0</order></actor>
  <actor><name>Tom Skerritt</name><role>Dallas</role><order>1</order></actor>
</movie>`
	n, err := ParseNFO([]byte(movie))
	if err != nil {
		t.Fatal(err)
	}
	m := n.Meta
	if n.Kind != "movie" || m.Title != "Alien" || m.SortTitle != "Alien 1" || m.Year != 1979 || m.RuntimeMin != 117 ||
		m.ContentRating != "R" || m.Rating != 8.1 || len(m.Genres) != 2 || m.IDs["tmdb"] != "348" || m.IDs["imdb"] != "tt0078748" ||
		m.Collection.Name != "Alien Collection" || len(m.Credits) != 4 || m.Credits[2].Character != "Ripley" {
		t.Fatalf("movie nfo: %+v", m)
	}

	ep := `<episodedetails><title>Pilot (1)</title><season>1</season><episode>1</episode><aired>2004-09-22</aired>
<plot>Crash.</plot><actor><name>Guest Star</name><role>Pilot</role></actor></episodedetails>`
	n, err = ParseNFO([]byte(ep))
	if err != nil {
		t.Fatal(err)
	}
	if n.Episode == nil || n.Episode.Episode != 1 || n.Episode.AirDate != "2004-09-22" || n.Episode.Credits[0].Role != "guest" {
		t.Fatalf("episode nfo: %+v", n.Episode)
	}

	// "URL only" files and XML followed by a URL.
	n, _ = ParseNFO([]byte("https://www.imdb.com/title/tt0133093/\n"))
	if n.Meta == nil || n.Meta.IDs["imdb"] != "tt0133093" {
		t.Fatalf("url nfo: %+v", n)
	}
	n, _ = ParseNFO([]byte("<movie><title>X</title><id>603</id></movie>\nhttps://www.themoviedb.org/movie/603"))
	if n.Meta.IDs["tmdb"] != "603" {
		t.Fatalf("id element: %+v", n.Meta.IDs)
	}
	// External entities are not resolved.
	evil := `<?xml version="1.0"?><!DOCTYPE movie [<!ENTITY x SYSTEM "file:///etc/passwd">]><movie><title>&x;</title></movie>`
	if n, err := ParseNFO([]byte(evil)); err == nil && n.Meta != nil && strings.Contains(n.Meta.Title, "root:") {
		t.Fatal("external entity resolved")
	}
	if n, err := ReadNFO(filepath.Join(t.TempDir(), "missing.nfo")); n != nil || err != nil {
		t.Fatal("missing file should be (nil, nil)")
	}
}

func TestLocalArtwork(t *testing.T) {
	dir := t.TempDir()
	movieDir := filepath.Join(dir, "Alien (1979)")
	os.MkdirAll(movieDir, 0o755)
	for _, f := range []string{"Alien (1979).mkv", "Poster.JPG", "fanart.jpg", "clearlogo.png", "Alien (1979)-thumb.jpg"} {
		os.WriteFile(filepath.Join(movieDir, f), []byte("x"), 0o644)
	}
	art := MovieArtwork(filepath.Join(movieDir, "Alien (1979).mkv"), true)
	kinds := map[string]string{}
	for _, a := range art {
		kinds[a.Kind] = filepath.Base(a.Path)
	}
	if kinds["poster"] != "Poster.JPG" || kinds["backdrop"] != "fanart.jpg" || kinds["logo"] != "clearlogo.png" || kinds["thumb"] != "Alien (1979)-thumb.jpg" {
		t.Fatalf("movie art: %v", kinds)
	}
	// Loose files in a shared folder only use stem-prefixed artwork.
	os.WriteFile(filepath.Join(dir, "poster.jpg"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "Heat.mkv"), []byte("x"), 0o644)
	if art := MovieArtwork(filepath.Join(dir, "Heat.mkv"), false); len(art) != 0 {
		t.Fatalf("shared folder art leaked: %+v", art)
	}
	os.WriteFile(filepath.Join(dir, "season01-poster.jpg"), []byte("x"), 0o644)
	if p := SeasonPoster(dir, "", 1); filepath.Base(p) != "season01-poster.jpg" {
		t.Fatalf("season poster: %q", p)
	}
}

func TestScoreBasics(t *testing.T) {
	exact := Score(Candidate{Title: "Heat", Year: 1995, Popularity: 40}, "Heat", 1995)
	wrongYear := Score(Candidate{Title: "Heat", Year: 1986, Popularity: 6}, "Heat", 1995)
	if exact < acceptScore || wrongYear >= acceptScore {
		t.Fatalf("scores: %.1f %.1f", exact, wrongYear)
	}
	if similarity("The Matrix", "Matrix") != 1 || similarity("Ocean's Eleven", "Oceans 11") > 0.8 {
		t.Fatal("similarity")
	}
	if title, country := splitCountryHint("The Office (US)"); title != "The Office" || country != "US" {
		t.Fatal("country hint")
	}
}
