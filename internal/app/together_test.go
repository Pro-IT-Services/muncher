package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestTogetherAPI: a group for a title, joined from its link by someone
// who may see the title and refused to someone who may not; changes reach
// members as live events.
func TestTogetherAPI(t *testing.T) {
	t.Setenv("MUNCHER_TMDB_KEY", "")
	owner, _, stop := setUp(t)
	defer stop()
	media := t.TempDir()
	os.MkdirAll(filepath.Join(media, "Clip (2024)"), 0o755)
	os.WriteFile(filepath.Join(media, "Clip (2024)", "clip.mkv"), []byte("not really a video"), 0o644)
	lib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Movies", "kind": "movie", "paths": []string{media}}, 201)["id"].(string)
	waitIdle(t, owner)
	clip := idsByTitle(t, owner, lib)["Clip"]
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "alice", "password": "alices long passphrase"}, 201)
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "bob", "password": "bobs long passphrase",
		"allLibraries": false, "libraryIds": []string{}}, 201)
	alice := signIn(t, owner, "alice", "alices long passphrase")
	bob := signIn(t, owner, "bob", "bobs long passphrase")
	events, closeEvents := openEvents(t, alice)
	defer closeEvents()

	created := owner.do("POST", "/api/v1/together", map[string]any{"itemId": clip, "positionMs": 5000}, 201)
	g := created["group"].(map[string]any)
	id, ownerMember := g["id"].(string), created["memberId"].(string)
	if g["playing"] != false || g["positionMs"] != 5000.0 {
		t.Fatalf("group: %v", g)
	}
	bob.do("POST", "/api/v1/together", map[string]any{"itemId": clip}, 404)
	bob.do("POST", "/api/v1/together/"+id+"/join", nil, 404) // a link does not open hidden titles
	joined := alice.do("POST", "/api/v1/together/"+id+"/join", nil, 200)
	aliceMember := joined["memberId"].(string)
	if len(joined["group"].(map[string]any)["members"].([]any)) != 2 {
		t.Fatalf("joined: %v", joined)
	}
	alice.do("POST", "/api/v1/together/"+id+"/command", map[string]any{"memberId": ownerMember, "action": "play"}, 403)
	owner.do("POST", "/api/v1/together/"+id+"/command", map[string]any{"memberId": ownerMember, "action": "play", "positionMs": 6000}, 200)
	e := waitEvent(t, events, func(e sseEvent) bool { return e.Type == "together" && e.Data["playing"] == true })
	if e.Data["positionMs"] != 6000.0 || e.Data["id"] != id {
		t.Fatalf("event: %v", e.Data)
	}
	st := alice.do("POST", "/api/v1/together/"+id+"/command", map[string]any{"memberId": aliceMember, "action": "buffering"}, 200)
	if st["playing"] != false || st["waiting"] != true {
		t.Fatalf("held: %v", st)
	}
	time.Sleep(20 * time.Millisecond)
	st = alice.do("POST", "/api/v1/together/"+id+"/command", map[string]any{"memberId": aliceMember, "action": "ready"}, 200)
	if st["playing"] != true {
		t.Fatalf("resumed: %v", st)
	}
	alice.do("POST", "/api/v1/together/"+id+"/command", map[string]any{"memberId": aliceMember, "action": "jump"}, 422)
	alice.do("POST", "/api/v1/together/"+id+"/leave", map[string]any{"memberId": aliceMember}, 204)
	owner.do("POST", "/api/v1/together/"+id+"/leave", map[string]any{"memberId": ownerMember}, 204)
	owner.do("GET", "/api/v1/together/"+id, nil, 404) // ended with the last member
}
