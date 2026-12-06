package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReverseSortAndSummaries: library lists can be read the other way round (oldest, lowest,
// Z first), page by page; and a TV app can fetch the header details of many titles in one call.
func TestReverseSortAndSummaries(t *testing.T) {
	c, _, stop := setUp(t)
	defer stop()

	media := t.TempDir()
	for _, name := range []string{"Alien (1979)", "Heat (1995)", "Dune (2021)"} {
		p := filepath.Join(media, name, name+".mkv")
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("not really a video"), 0o644)
	}
	lib := c.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Movies", "kind": "movie", "paths": []string{media}}, 201)
	libID := lib["id"].(string)
	waitIdle(t, c)

	titles := func(query string) string {
		t.Helper()
		var page itemPage
		getJSON(t, c, "/api/v1/libraries/"+libID+"/items?"+query, &page)
		if page.Total != 3 {
			t.Fatalf("%s: total %d", query, page.Total)
		}
		var out []string
		for _, it := range page.Items {
			out = append(out, it["title"].(string))
		}
		return strings.Join(out, ",")
	}
	for query, want := range map[string]string{
		"sort=year":                               "Dune,Heat,Alien",
		"sort=year&reverse=true":                  "Alien,Heat,Dune",
		"sort=title":                              "Alien,Dune,Heat",
		"sort=title&reverse=true":                 "Heat,Dune,Alien",
		"sort=year&reverse=true&limit=2":          "Alien,Heat",
		"sort=year&reverse=true&limit=2&offset=2": "Dune",
		"sort=year&reverse=true&offset=5":         "",
	} {
		if got := titles(query); got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}

	var page itemPage
	getJSON(t, c, "/api/v1/libraries/"+libID+"/items?sort=title", &page)
	ids := []string{page.Items[2]["id"].(string), "nope", page.Items[0]["id"].(string)}
	var sums []map[string]any
	getJSON(t, c, "/api/v1/items/summaries?ids="+strings.Join(ids, ","), &sums)
	if len(sums) != 2 || sums[0]["title"] != "Heat" || sums[1]["title"] != "Alien" || sums[1]["year"] != float64(1979) {
		t.Fatalf("summaries: %v", sums)
	}
	if _, ok := sums[0]["genres"].([]any); !ok {
		t.Fatalf("genres should be a list: %v", sums[0])
	}
	var many []string
	for i := 0; i <= 100; i++ {
		many = append(many, fmt.Sprintf("id%d", i))
	}
	c.do("GET", "/api/v1/items/summaries?ids="+strings.Join(many, ","), nil, 400)
}
