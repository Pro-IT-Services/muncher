package app

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Titles the server has more than once are listed with every copy's path
// and what differs, admins are told after the scan, and nothing is removed.
func TestDuplicates(t *testing.T) {
	t.Setenv("MUNCHER_TMDB_KEY", "")
	c, _, stop := setUp(t)
	defer stop()
	media := t.TempDir()
	put := func(rel, content string) string {
		p := filepath.Join(media, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Two files of one film in one library, and the film again in another.
	a1 := put("Movies/Alien (1979)/Alien (1979).mkv", "alien one")
	a2 := put("Movies/Alien (1979) 2160p/Alien.1979.2160p.mkv", "alien in four k, a bigger file")
	a3 := put("More/Alien (1979).mkv", "alien one")
	put("Movies/Heat (1995)/Heat (1995).mkv", "heat")
	// An episode twice, and the show again in another library with another episode.
	e1 := put("TV/Show/Season 1/Show S01E01.mkv", "episode one")
	e2 := put("TV/Show/Season 1/Show.S01E01.720p.mkv", "episode one, smaller")
	put("TV2/Show/Season 1/Show S01E01.mkv", "episode one")
	put("TV2/Show/Season 1/Show S01E03.mkv", "episode three")

	lib := func(name, kind string) {
		c.do("POST", "/api/v1/admin/libraries", map[string]any{"name": name, "kind": kind, "paths": []string{filepath.Join(media, name)}}, 201)
	}
	lib("Movies", "movie")
	lib("More", "movie")
	lib("TV", "show")
	lib("TV2", "show")
	waitIdle(t, c)

	type copyJSON struct {
		Library string   `json:"library"`
		Paths   []string `json:"paths"`
		Size    int64    `json:"size"`
		Only    []string `json:"only"`
	}
	type group struct {
		Kind        string     `json:"kind"`
		ItemKind    string     `json:"itemKind"`
		Title       string     `json:"title"`
		ItemID      string     `json:"itemId"`
		Reason      string     `json:"reason"`
		Identical   bool       `json:"identical"`
		Differences []string   `json:"differences"`
		Copies      []copyJSON `json:"copies"`
	}
	var res struct {
		Groups []group `json:"groups"`
	}
	getJSON(t, c, "/api/v1/admin/duplicates", &res)
	byTitle := map[string]group{}
	for _, g := range res.Groups {
		byTitle[g.Kind+" "+g.Title] = g
	}
	if len(res.Groups) != 3 {
		t.Fatalf("groups: %+v", res.Groups)
	}
	paths := func(g group) string {
		var ps []string
		for _, c := range g.Copies {
			ps = append(ps, c.Paths...)
		}
		sort.Strings(ps)
		return strings.Join(ps, "\n")
	}
	want := func(ps ...string) string { sort.Strings(ps); return strings.Join(ps, "\n") }

	// Alien: the two versions in Movies and the copy in More, joined by name.
	alien := byTitle["titles Alien"]
	if alien.ItemKind != "movie" || alien.Reason != "name" || alien.Identical || paths(alien) != want(a1, a2, a3) {
		t.Fatalf("alien: %+v", alien)
	}
	if !contains(alien.Differences, "size") {
		t.Fatalf("alien differences: %v", alien.Differences)
	}
	// The episode's two files.
	ep := byTitle["versions Show S01E01"]
	if ep.ItemKind != "episode" || paths(ep) != want(e1, e2) {
		t.Fatalf("episode: %+v", ep)
	}
	// The show in two libraries: its folders, and what only one has.
	show := byTitle["titles Show"]
	if show.ItemKind != "show" || len(show.Copies) != 2 || !contains(show.Differences, "episodes") {
		t.Fatalf("show: %+v", show)
	}
	for _, cp := range show.Copies {
		want := filepath.Join(media, cp.Library, "Show")
		if len(cp.Paths) != 1 || cp.Paths[0] != want {
			t.Fatalf("show folder: %+v, want %s", cp, want)
		}
		if cp.Library == "TV2" && strings.Join(cp.Only, ",") != "S01E03" {
			t.Fatalf("only in TV2: %+v", cp)
		}
	}

	// One title's copies, for its page.
	g := c.do("GET", "/api/v1/admin/items/"+ep.ItemID+"/copies", nil, 200)["group"].(map[string]any)
	if len(g["copies"].([]any)) != 2 {
		t.Fatalf("copies: %v", g)
	}
	heat := idsByTitle(t, c, moviesLibrary(t, c))["Heat"]
	if g := c.do("GET", "/api/v1/admin/items/"+heat+"/copies", nil, 200); g["group"] != nil {
		t.Fatalf("heat has one copy: %v", g)
	}

	// Admins were told.
	var n struct {
		Items []map[string]any `json:"items"`
	}
	getJSON(t, c, "/api/v1/me/notifications", &n)
	told := false
	for _, it := range n.Items {
		if strings.Contains(it["title"].(string), "more than once") && it["link"] == "/admin/duplicates" {
			told = true
		}
	}
	if !told {
		t.Fatalf("notifications: %v", n.Items)
	}

	// Every file is still there.
	for _, p := range []string{a1, a2, a3, e1, e2} {
		if !exists(p) {
			t.Fatalf("%s is gone", p)
		}
	}
}

// moviesLibrary is the id of the Movies library.
func moviesLibrary(t *testing.T, c *client) string {
	t.Helper()
	var libs []map[string]any
	getJSON(t, c, "/api/v1/libraries", &libs)
	for _, l := range libs {
		if l["name"] == "Movies" {
			return l["id"].(string)
		}
	}
	t.Fatal("no Movies library")
	return ""
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
