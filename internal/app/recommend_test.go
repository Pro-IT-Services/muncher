package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestRecommendations: someone who watched crime films is recommended the
// other crime films first, sees More like this, can say "not interested",
// and an admin can switch it all off.
func TestRecommendations(t *testing.T) {
	t.Setenv("MUNCHER_TMDB_KEY", "")
	owner, _, stop := setUp(t)
	defer stop()

	media := t.TempDir()
	film := func(name, year string, genres ...string) {
		dir := filepath.Join(media, name+" ("+year+")")
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, name+".mkv"), []byte("not really a video "+name), 0o644)
		nfo := "<movie><title>" + name + "</title><year>" + year + "</year>"
		for _, g := range genres {
			nfo += "<genre>" + g + "</genre>"
		}
		os.WriteFile(filepath.Join(dir, name+".nfo"), []byte(nfo+"</movie>"), 0o644)
	}
	for k, n := range []string{"Heist", "Precinct", "Getaway", "Stakeout", "Ransom"} {
		film(n, "199"+string(rune('0'+k)), "Crime", "Thriller")
	}
	for k, n := range []string{"Wedding", "Roommates", "Holiday", "Picnic"} {
		film(n, "200"+string(rune('0'+k)), "Comedy", "Romance")
	}
	lib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Movies", "kind": "movie", "paths": []string{media}}, 201)["id"].(string)
	waitIdle(t, owner)
	ids := idsByTitle(t, owner, lib)
	if len(ids) != 9 {
		t.Fatalf("library: %v", ids)
	}
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "dad", "password": "dads long passphrase"}, 201)
	dad := signIn(t, owner, "dad", "dads long passphrase")
	dad.do("POST", "/api/v1/items/"+ids["Heist"]+"/played", map[string]any{"played": true}, 204)
	dad.do("POST", "/api/v1/items/"+ids["Precinct"]+"/played", map[string]any{"played": true}, 204)

	type card struct {
		id, title, reason string
	}
	forYou := func(c *client) []card {
		t.Helper()
		rows := c.do("GET", "/api/v1/recommendations", nil, 200)["rows"].([]any)
		if len(rows) == 0 {
			return nil
		}
		row := rows[0].(map[string]any)
		if row["kind"] != "forYou" {
			t.Fatalf("first row: %v", row)
		}
		var out []card
		for _, it := range row["items"].([]any) {
			m := it.(map[string]any)
			out = append(out, card{m["id"].(string), m["title"].(string), m["reason"].(map[string]any)["kind"].(string)})
		}
		return out
	}
	crime := func(title string) bool { return slices.Contains([]string{"Getaway", "Stakeout", "Ransom"}, title) }
	// The index follows the scan and metadata a few seconds later.
	var got []card
	for deadline := time.Now().Add(30 * time.Second); ; {
		got = forYou(dad)
		if len(got) >= 3 && crime(got[0].title) && crime(got[1].title) && crime(got[2].title) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("crime films not first for a crime watcher: %v", got)
		}
		time.Sleep(500 * time.Millisecond)
	}
	for _, c := range got {
		if c.title == "Heist" || c.title == "Precinct" {
			t.Errorf("watched %s recommended", c.title)
		}
		if c.reason == "" {
			t.Errorf("%s has no reason", c.title)
		}
	}
	if got[0].reason != "watched" && got[0].reason != "genre" {
		t.Errorf("reason for %s: %s", got[0].title, got[0].reason)
	}

	// More like this.
	sim := dad.do("GET", "/api/v1/items/"+ids["Heist"]+"/similar?limit=3", nil, 200)["items"].([]any)
	if len(sim) != 3 {
		t.Fatalf("similar: %v", sim)
	}
	for _, s := range sim {
		if title := s.(map[string]any)["title"].(string); !crime(title) && title != "Precinct" {
			t.Errorf("%s is like Heist?", title)
		}
	}
	dad.do("GET", "/api/v1/items/"+ids["Heist"]+"/similar?limit=0", nil, 400)

	// Not interested.
	first := got[0]
	dad.do("POST", "/api/v1/items/"+first.id+"/not-interested", map[string]any{"notInterested": true}, 200)
	if ud := dad.do("GET", "/api/v1/items/"+first.id, nil, 200)["userData"].(map[string]any); ud["notInterested"] != true {
		t.Errorf("item page userData: %v", ud)
	}
	for _, c := range forYou(dad) {
		if c.id == first.id {
			t.Errorf("%s recommended after 'not interested'", c.title)
		}
	}
	if ud := owner.do("GET", "/api/v1/items/"+first.id, nil, 200)["userData"].(map[string]any); ud["notInterested"] != nil {
		t.Errorf("someone else's 'not interested' shows for the owner: %v", ud)
	}
	dad.do("POST", "/api/v1/items/"+first.id+"/not-interested", map[string]any{"notInterested": false}, 200)
	back := false
	for _, c := range forYou(dad) {
		back = back || c.id == first.id
	}
	if !back {
		t.Errorf("%s not back after taking 'not interested' back", first.title)
	}

	// A new person gets picks too (top rated and newest), all reasons from the prior.
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "mom", "password": "moms long passphrase"}, 201)
	mom := signIn(t, owner, "mom", "moms long passphrase")
	if fresh := forYou(mom); len(fresh) != 9 {
		t.Errorf("a new person's picks: %v", fresh)
	}

	// Switched off: the endpoints close.
	owner.do("PUT", "/api/v1/admin/settings/features", map[string]any{"recommendations": false}, 200)
	dad.do("GET", "/api/v1/recommendations", nil, 404)
	dad.do("GET", "/api/v1/items/"+ids["Heist"]+"/similar", nil, 404)
	if f := dad.do("GET", "/api/v1/system/info", nil, 200)["features"].(map[string]any); f["recommendations"] != false {
		t.Errorf("features: %v", f)
	}
	owner.do("PUT", "/api/v1/admin/settings/features", map[string]any{"recommendations": true}, 200)
}
