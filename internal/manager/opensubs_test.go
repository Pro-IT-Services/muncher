package manager

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// fakeOpenSubtitles mimics the parts of the API Muncher uses.
func fakeOpenSubtitles(t *testing.T) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Download links are plain files: no key needed there.
		if !strings.HasPrefix(r.URL.Path, "/file/") && (r.Header.Get("Api-Key") != "test-key" || !strings.HasPrefix(r.Header.Get("User-Agent"), "Muncher v")) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch {
		case r.URL.Path == "/api/v1/login":
			var in map[string]string
			json.NewDecoder(r.Body).Decode(&in)
			if in["password"] != "secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"token": "tok"})
		case r.URL.Path == "/api/v1/subtitles":
			q := r.URL.Query()
			hashMatch := q.Get("moviehash") != ""
			json.NewEncoder(w).Encode(map[string]any{"data": []any{
				map[string]any{"attributes": map[string]any{"language": "sk", "release": "Other.Release", "download_count": 900,
					"files": []any{map[string]any{"file_id": 11}}}},
				map[string]any{"attributes": map[string]any{"language": "sk", "release": "Exact.Release", "download_count": 10,
					"moviehash_match": hashMatch, "files": []any{map[string]any{"file_id": 22}}}},
			}})
		case r.URL.Path == "/api/v1/download":
			if r.Header.Get("Authorization") != "Bearer tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"link": srv.URL + "/file/22.srt", "remaining": 19})
		case r.URL.Path == "/file/22.srt":
			w.Write([]byte("1\r\n00:00:01,000 --> 00:00:02,000\r\nAhoj sv\xe4t\r\n")) // Windows-1250 "svät"
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestMovieHash(t *testing.T) {
	// A known answer: 128 KiB of zeros hashes to its size.
	p := filepath.Join(t.TempDir(), "zeros.bin")
	os.WriteFile(p, make([]byte, 128<<10), 0o644)
	h, err := MovieHash(p)
	if err != nil || h != "0000000000020000" {
		t.Fatalf("%s %v", h, err)
	}
	small := filepath.Join(t.TempDir(), "small")
	os.WriteFile(small, []byte("x"), 0o644)
	if _, err := MovieHash(small); err == nil {
		t.Fatal("tiny file hashed")
	}
}

func TestOpenSubtitlesSearchDownloadSave(t *testing.T) {
	srv := fakeOpenSubtitles(t)
	t.Setenv("MUNCHER_OPENSUBTITLES_URL", srv.URL+"/api/v1")
	root, movies, tv := messy(t)
	l := scanned(t, movies, tv)

	bad := NewOpenSubtitles("test-key", "me", "wrong")
	if _, err := bad.Download(bg, 22, "sk"); err != ErrSubtitleAuth {
		t.Fatalf("wrong password: %v", err)
	}
	os := NewOpenSubtitles("test-key", "me", "secret")
	res, err := os.Search(bg, SubtitleQuery{MovieHash: "0123456789abcdef", TMDbID: "949", Languages: []string{"sk"}})
	must(t, err)
	if len(res) != 2 || !res[0].HashMatch || res[0].FileID != 22 {
		t.Fatalf("exact matches first: %+v", res)
	}
	data, err := os.Download(bg, 22, "sk")
	must(t, err)
	if !strings.Contains(string(data), "svät") {
		t.Fatalf("not converted to UTF-8: %q", data)
	}

	// Saved next to the video as an undoable change.
	var heat *domain.MediaFile
	files, _ := l.store.Media().ListFilesByLibrary(bg, l.libs["movies"].ID)
	for _, f := range files {
		if strings.HasSuffix(f.Path, "heat.1995.mkv") {
			heat = f
		}
	}
	before := tree(t, root)
	plan, err := PlanSubtitle(bg, l.store, heat, "", "sk", false, data, t.TempDir(), l.user.ID)
	must(t, err)
	must(t, plan.Save(bg, l.store))
	j := &Journal{Store: l.store}
	must(t, j.Apply(bg, plan.Batch.ID))
	if b, err := readFile(filepath.Join(movies, "heat.1995.sk.srt")); err != nil || !strings.Contains(b, "svät") {
		t.Fatalf("saved subtitle: %v %q", err, b)
	}
	// A second one in the same language gets its own name.
	plan2, err := PlanSubtitle(bg, l.store, heat, "", "sk", false, data, t.TempDir(), l.user.ID)
	must(t, err)
	if !strings.HasSuffix(plan2.Ops[0].Dst, "heat.1995.sk.2.srt") {
		t.Fatal(plan2.Ops[0].Dst)
	}
	if _, err := PlanSubtitle(bg, l.store, heat, "", "../x", false, data, t.TempDir(), l.user.ID); err == nil {
		t.Fatal("bad language code accepted")
	}
	must(t, j.Undo(bg, plan.Batch.ID))
	if d := diff(before, tree(t, root)); d != "" {
		t.Fatalf("undo:\n%s", d)
	}
	_ = db.Now
}

func readFile(p string) (string, error) {
	b, err := os.ReadFile(p)
	return string(b), err
}
