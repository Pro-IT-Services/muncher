package fulfil

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// Radarr adds movies to a Radarr server (API v3, used by Radarr 3 to 5).
type Radarr struct{ *arr }

func (r *Radarr) Info(ctx context.Context) (*Info, error) { return r.info(ctx) }

func (r *Radarr) Send(ctx context.Context, req Request, o Options) (string, string, error) {
	if req.MediaType != "movie" {
		return "", "", errors.New("Radarr only handles movies")
	}
	tmdb := strconv.Itoa(req.TmdbID)
	var existing []map[string]any
	if err := r.do(ctx, http.MethodGet, "/api/v3/movie?tmdbId="+url.QueryEscape(tmdb), nil, &existing); err != nil {
		return "", "", err
	}
	if len(existing) > 0 {
		m := existing[0]
		id := intOf(m["id"])
		if id == 0 {
			return "", "", errors.New("Radarr gave an unexpected answer")
		}
		if monitored, _ := m["monitored"].(bool); !monitored {
			m["monitored"] = true
			if err := r.do(ctx, http.MethodPut, "/api/v3/movie/"+strconv.Itoa(id), m, nil); err != nil {
				return "", "", err
			}
		}
		if hasFile, _ := m["hasFile"].(bool); !hasFile && o.search() {
			if err := r.command(ctx, map[string]any{"name": "MoviesSearch", "movieIds": []int{id}}); err != nil {
				return "", "", err
			}
		}
		return strconv.Itoa(id), "Already in Radarr; monitored and searched", nil
	}
	if o.QualityProfileID == 0 || o.RootFolder == "" {
		return "", "", errors.New("choose a quality profile and a root folder for this Radarr server first")
	}
	var m map[string]any
	if err := r.do(ctx, http.MethodGet, "/api/v3/movie/lookup/tmdb?tmdbId="+url.QueryEscape(tmdb), nil, &m); err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", "", fmt.Errorf("Radarr could not find TMDb movie %d", req.TmdbID)
		}
		return "", "", err
	}
	minAvail := o.MinimumAvailability
	if minAvail == "" {
		minAvail = "released"
	}
	tags := o.Tags
	if tags == nil {
		tags = []int{}
	}
	m["qualityProfileId"] = o.QualityProfileID
	m["rootFolderPath"] = o.RootFolder
	m["monitored"] = true
	m["minimumAvailability"] = minAvail
	m["tags"] = tags
	m["addOptions"] = map[string]any{"searchForMovie": o.search()}
	delete(m, "id")
	var added map[string]any
	if err := r.do(ctx, http.MethodPost, "/api/v3/movie", m, &added); err != nil {
		return "", "", err
	}
	id := intOf(added["id"])
	if id == 0 {
		return "", "", errors.New("Radarr did not say what id it gave the movie")
	}
	detail := "Added to Radarr"
	if o.search() {
		detail += " and searching"
	}
	return strconv.Itoa(id), detail, nil
}

func (r *Radarr) Status(ctx context.Context, ref string, _ Request) (Status, error) {
	if _, err := strconv.Atoi(ref); err != nil {
		return Status{}, fmt.Errorf("bad Radarr id %q", ref)
	}
	var m struct {
		HasFile   bool `json:"hasFile"`
		Monitored bool `json:"monitored"`
	}
	if err := r.do(ctx, http.MethodGet, "/api/v3/movie/"+ref, nil, &m); err != nil {
		if errors.Is(err, ErrNotFound) {
			return Status{State: "missing", Detail: "No longer in Radarr"}, nil
		}
		return Status{}, err
	}
	if m.HasFile {
		return Status{State: "downloaded", Detail: "Downloaded; waiting for the library to pick it up"}, nil
	}
	var queue []queueItem
	if err := r.do(ctx, http.MethodGet, "/api/v3/queue/details?movieId="+ref, nil, &queue); err == nil {
		if d, ok := queueProgress(queue); ok {
			return Status{State: "downloading", Detail: d}, nil
		}
	}
	if !m.Monitored {
		return Status{State: "sent", Detail: "In Radarr but not monitored"}, nil
	}
	return Status{State: "sent", Detail: "Waiting for a release"}, nil
}

func intOf(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}
