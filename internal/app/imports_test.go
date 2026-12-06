package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// importKey is the made-up API key of the fake Jellyfin server.
const importKey = "0c9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f"

// fakeJellyfin answers like a Jellyfin server with one person who watched
// nothing.
func fakeJellyfin(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/System/Info/Public" {
			json.NewEncoder(w).Encode(map[string]any{"Id": "f00dfeed", "ServerName": "Den"})
			return
		}
		if !strings.Contains(r.Header.Get("Authorization"), `Token="`+importKey+`"`) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/Users":
			json.NewEncoder(w).Encode([]map[string]any{{"Id": "d4d", "Name": "Dad"}})
		case "/Items":
			json.NewEncoder(w).Encode(map[string]any{"Items": []any{}, "TotalRecordCount": 0})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// waitRun polls a run until it leaves state.
func waitRun(c *client, id, state string) map[string]any {
	c.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		run := c.do("GET", "/api/v1/admin/import/runs/"+id, nil, 200)
		if run["state"] != state {
			return run
		}
		time.Sleep(50 * time.Millisecond)
	}
	c.t.Fatalf("import %s still %s", id, state)
	return nil
}

// Imports are the owner's: admins and others are refused. The owner
// previews and applies; the API key is never answered.
func TestImportRoutes(t *testing.T) {
	owner, _, stop := setUpDatabase(t, map[string]any{"driver": "sqlite"})
	defer stop()
	jf := fakeJellyfin(t)
	dadID := owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "dad", "password": "dads long passphrase"}, 201)["id"].(string)
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "adm", "password": "admins long passphrase", "role": "admin"}, 201)
	adm := signIn(t, owner, "adm", "admins long passphrase")
	adm.enable2FA("admins long passphrase")
	dad := signIn(t, owner, "dad", "dads long passphrase")

	req := map[string]any{"source": "jellyfin", "address": jf.URL, "apiKey": importKey}
	for _, c := range []*client{adm, dad} {
		c.do("GET", "/api/v1/admin/import/runs", nil, 403)
		c.do("POST", "/api/v1/admin/import/runs", req, 403)
		c.do("GET", "/api/v1/admin/import/runs/x", nil, 403)
		c.do("DELETE", "/api/v1/admin/import/runs/x", nil, 403)
		c.do("POST", "/api/v1/admin/import/runs/x/apply", map[string]any{"apiKey": importKey, "users": map[string]string{}}, 403)
	}

	owner.do("POST", "/api/v1/admin/import/runs", map[string]any{"source": "jellyfin", "address": "ftp://x", "apiKey": importKey}, 422)
	owner.do("POST", "/api/v1/admin/import/runs", map[string]any{"source": "jellyfin", "address": jf.URL, "apiKey": "short"}, 422)
	owner.do("POST", "/api/v1/admin/import/runs", map[string]any{"source": "plex", "path": "relative.db"}, 422)
	owner.do("GET", "/api/v1/admin/import/runs/nope", nil, 404)

	var seen []string
	keep := func(v any) {
		raw, _ := json.Marshal(v)
		seen = append(seen, string(raw))
	}
	run := owner.do("POST", "/api/v1/admin/import/runs", req, 202)
	keep(run)
	id := run["id"].(string)
	run = waitRun(owner, id, "previewing")
	keep(run)
	if run["state"] != "previewed" {
		t.Fatalf("preview: %v", run)
	}
	// An import's task is the owner's to stop: an admin is refused in the
	// generic task routes too.
	jobID, _ := run["jobId"].(string)
	if jobID == "" {
		t.Fatalf("no job id: %v", run)
	}
	adm.do("POST", "/api/v1/admin/jobs/"+jobID+"/cancel", nil, 403)
	owner.do("POST", "/api/v1/admin/jobs/"+jobID+"/cancel", nil, 409) // ended already
	users := run["report"].(map[string]any)["users"].([]any)
	if len(users) != 1 || users[0].(map[string]any)["suggestedUserId"] != dadID {
		t.Fatalf("people: %v", users)
	}

	// Applying needs the key again and a known person.
	owner.do("POST", "/api/v1/admin/import/runs/"+id+"/apply", map[string]any{"users": map[string]string{"d4d": dadID}}, 422)
	owner.do("POST", "/api/v1/admin/import/runs/"+id+"/apply", map[string]any{"apiKey": importKey, "users": map[string]string{"nobody": dadID}}, 422)
	owner.do("POST", "/api/v1/admin/import/runs/nope/apply", map[string]any{"apiKey": importKey, "users": map[string]string{"d4d": dadID}}, 404)
	keep(owner.do("POST", "/api/v1/admin/import/runs/"+id+"/apply", map[string]any{"apiKey": importKey, "users": map[string]string{"d4d": dadID}}, 202))
	run = waitRun(owner, id, "applying")
	keep(run)
	if run["state"] != "applied" {
		t.Fatalf("apply: %v", run)
	}
	keep(owner.do("GET", "/api/v1/admin/import/runs", nil, 200))
	seen = append(seen, rawGet(owner, "/api/v1/admin/jobs"), rawGet(owner, "/api/v1/admin/activity"))
	all := strings.Join(seen, "\n")
	if strings.Contains(all, importKey) {
		t.Fatal("the API key was answered")
	}
	for _, kind := range []string{"import.preview", "import.apply"} {
		if !strings.Contains(all, `"`+kind+`"`) {
			t.Fatalf("no %s in the activity log", kind)
		}
	}
	owner.do("DELETE", "/api/v1/admin/import/runs/"+id, nil, 204)
	owner.do("GET", "/api/v1/admin/import/runs/"+id, nil, 404)
}

// rawGet returns an answer's body as it is.
func rawGet(c *client, path string) string {
	c.t.Helper()
	resp, err := c.http.Get(c.base + path)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		c.t.Fatalf("GET %s: %d %s", path, resp.StatusCode, raw)
	}
	return string(raw)
}
