// Package arrfake is a stand-in Radarr or Sonarr for tests and development.
// It speaks the part of their v3 API that Muncher uses, keeps what it is
// sent in memory, and lets a test mark titles as downloaded.
package arrfake

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Server is a fake Radarr ("radarr") or Sonarr ("sonarr").
type Server struct {
	Kind    string
	Key     string
	Version string // e.g. "5.2.6"; Sonarr "3.x" also serves language profiles

	mu       sync.Mutex
	next     int
	Movies   map[int]map[string]any // by id
	Series   map[int]map[string]any
	Commands []map[string]any
	Queue    map[int][]map[string]any // by movie or series id
}

// New returns an empty server.
func New(kind, key string) *Server {
	v := "5.2.6"
	if kind == "sonarr" {
		v = "4.0.5"
	}
	return &Server{Kind: kind, Key: key, Version: v, next: 1, Movies: map[int]map[string]any{},
		Series: map[int]map[string]any{}, Queue: map[int][]map[string]any{}}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// SetDownloaded marks a movie as having its file, or every episode of a
// show's monitored seasons as downloaded.
func (s *Server) SetDownloaded(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.Movies[id]; m != nil {
		m["hasFile"] = true
	}
	if m := s.Series[id]; m != nil {
		for _, raw := range m["seasons"].([]any) {
			se := raw.(map[string]any)
			if mon, _ := se["monitored"].(bool); mon {
				se["statistics"] = map[string]any{"episodeFileCount": 10, "episodeCount": 10}
			}
		}
	}
}

// SetQueue puts a download in progress for a title.
func (s *Server) SetQueue(id int, size, left float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Queue[id] = []map[string]any{{"size": size, "sizeleft": left, "status": "downloading"}}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Api-Key") != s.Key {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"message": "Unauthorized"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/api/v3")
	q := r.URL.Query()
	name := "Radarr"
	if s.Kind == "sonarr" {
		name = "Sonarr"
	}
	switch {
	case p == "/system/status":
		writeJSON(w, 200, map[string]any{"appName": name, "version": s.Version})
	case p == "/qualityprofile":
		writeJSON(w, 200, []map[string]any{{"id": 1, "name": "Any"}, {"id": 4, "name": "HD-1080p"}})
	case p == "/rootfolder":
		root := "/data/movies"
		if s.Kind == "sonarr" {
			root = "/data/tv"
		}
		writeJSON(w, 200, []map[string]any{{"id": 1, "path": root, "freeSpace": int64(500) << 30}})
	case p == "/tag":
		writeJSON(w, 200, []map[string]any{{"id": 2, "label": "muncher"}})
	case p == "/languageprofile" && s.Kind == "sonarr" && strings.HasPrefix(s.Version, "3."):
		writeJSON(w, 200, []map[string]any{{"id": 1, "name": "English"}})
	case p == "/command" && r.Method == http.MethodPost:
		var c map[string]any
		_ = json.NewDecoder(r.Body).Decode(&c)
		s.Commands = append(s.Commands, c)
		writeJSON(w, 201, map[string]any{"id": len(s.Commands)})
	case p == "/queue/details":
		id, _ := strconv.Atoi(q.Get("movieId") + q.Get("seriesId"))
		list := s.Queue[id]
		if list == nil {
			list = []map[string]any{}
		}
		writeJSON(w, 200, list)
	case s.Kind == "radarr":
		s.radarr(w, r, p)
	case s.Kind == "sonarr":
		s.sonarr(w, r, p)
	default:
		writeJSON(w, 404, map[string]any{"message": "NotFound"})
	}
}

func (s *Server) radarr(w http.ResponseWriter, r *http.Request, p string) {
	q := r.URL.Query()
	switch {
	case p == "/movie/lookup/tmdb":
		id, _ := strconv.Atoi(q.Get("tmdbId"))
		if id <= 0 {
			writeJSON(w, 404, map[string]any{"message": "NotFound"})
			return
		}
		writeJSON(w, 200, map[string]any{"title": "Movie " + strconv.Itoa(id), "tmdbId": id, "year": 2000,
			"titleSlug": "movie-" + strconv.Itoa(id), "images": []any{}})
	case p == "/movie" && r.Method == http.MethodGet:
		out := []map[string]any{}
		want, _ := strconv.Atoi(q.Get("tmdbId"))
		for _, m := range s.Movies {
			if want == 0 || int(m["tmdbId"].(float64)) == want {
				out = append(out, m)
			}
		}
		writeJSON(w, 200, out)
	case p == "/movie" && r.Method == http.MethodPost:
		var m map[string]any
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			writeJSON(w, 400, []map[string]any{{"errorMessage": "bad body"}})
			return
		}
		for _, field := range []string{"qualityProfileId", "rootFolderPath", "tmdbId", "title"} {
			if m[field] == nil {
				writeJSON(w, 400, []map[string]any{{"propertyName": field, "errorMessage": "'" + field + "' must not be empty."}})
				return
			}
		}
		for _, old := range s.Movies {
			if old["tmdbId"] == m["tmdbId"] {
				writeJSON(w, 400, []map[string]any{{"errorMessage": "This movie has already been added"}})
				return
			}
		}
		id := s.next
		s.next++
		m["id"] = float64(id)
		m["hasFile"] = false
		s.Movies[id] = m
		writeJSON(w, 201, m)
	case strings.HasPrefix(p, "/movie/"):
		id, _ := strconv.Atoi(strings.TrimPrefix(p, "/movie/"))
		m := s.Movies[id]
		if m == nil {
			writeJSON(w, 404, map[string]any{"message": "NotFound"})
			return
		}
		if r.Method == http.MethodPut {
			var upd map[string]any
			_ = json.NewDecoder(r.Body).Decode(&upd)
			for k, v := range upd {
				m[k] = v
			}
		}
		writeJSON(w, 200, m)
	default:
		writeJSON(w, 404, map[string]any{"message": "NotFound"})
	}
}

func (s *Server) sonarr(w http.ResponseWriter, r *http.Request, p string) {
	q := r.URL.Query()
	switch {
	case p == "/series/lookup":
		tvdb, _ := strconv.Atoi(strings.TrimPrefix(q.Get("term"), "tvdb:"))
		if tvdb <= 0 {
			writeJSON(w, 200, []any{})
			return
		}
		writeJSON(w, 200, []map[string]any{{"title": "Show " + strconv.Itoa(tvdb), "tvdbId": tvdb, "year": 2008,
			"titleSlug": "show-" + strconv.Itoa(tvdb), "seasons": []any{
				map[string]any{"seasonNumber": 0, "monitored": true},
				map[string]any{"seasonNumber": 1, "monitored": true},
				map[string]any{"seasonNumber": 2, "monitored": true},
				map[string]any{"seasonNumber": 3, "monitored": true},
			}}})
	case p == "/series" && r.Method == http.MethodGet:
		out := []map[string]any{}
		want, _ := strconv.Atoi(q.Get("tvdbId"))
		for _, m := range s.Series {
			if want == 0 || int(m["tvdbId"].(float64)) == want {
				out = append(out, m)
			}
		}
		writeJSON(w, 200, out)
	case p == "/series" && r.Method == http.MethodPost:
		var m map[string]any
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			writeJSON(w, 400, []map[string]any{{"errorMessage": "bad body"}})
			return
		}
		need := []string{"qualityProfileId", "rootFolderPath", "tvdbId", "title"}
		if strings.HasPrefix(s.Version, "3.") {
			need = append(need, "languageProfileId")
		}
		for _, field := range need {
			if m[field] == nil {
				writeJSON(w, 400, []map[string]any{{"propertyName": field, "errorMessage": "'" + field + "' must not be empty."}})
				return
			}
		}
		id := s.next
		s.next++
		m["id"] = float64(id)
		for _, raw := range m["seasons"].([]any) {
			raw.(map[string]any)["statistics"] = map[string]any{"episodeFileCount": 0, "episodeCount": 10}
		}
		s.Series[id] = m
		writeJSON(w, 201, m)
	case strings.HasPrefix(p, "/series/"):
		id, _ := strconv.Atoi(strings.TrimPrefix(p, "/series/"))
		m := s.Series[id]
		if m == nil {
			writeJSON(w, 404, map[string]any{"message": "NotFound"})
			return
		}
		if r.Method == http.MethodPut {
			var upd map[string]any
			_ = json.NewDecoder(r.Body).Decode(&upd)
			for k, v := range upd {
				m[k] = v
			}
		}
		writeJSON(w, 200, m)
	default:
		writeJSON(w, 404, map[string]any{"message": "NotFound"})
	}
}
