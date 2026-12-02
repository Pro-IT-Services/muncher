package fulfil

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Sonarr adds shows to a Sonarr server (API v3, used by Sonarr 3 and 4).
// Only the requested seasons are monitored.
type Sonarr struct{ *arr }

func (s *Sonarr) Info(ctx context.Context) (*Info, error) {
	in, err := s.info(ctx)
	if err != nil {
		return nil, err
	}
	if s.isV3(in.Version) {
		var lp []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		}
		if err := s.do(ctx, http.MethodGet, "/api/v3/languageprofile", nil, &lp); err == nil {
			for _, l := range lp {
				in.LanguageProfiles = append(in.LanguageProfiles, Choice{ID: l.ID, Name: l.Name})
			}
		}
	}
	return in, nil
}

// isV3 reports whether the server is Sonarr 3, which still has language profiles.
func (s *Sonarr) isV3(version string) bool {
	return strings.HasPrefix(strings.TrimPrefix(version, "Sonarr "), "3.")
}

func (s *Sonarr) Send(ctx context.Context, req Request, o Options) (string, string, error) {
	if req.MediaType != "show" {
		return "", "", errors.New("Sonarr only handles shows")
	}
	if req.TvdbID == 0 {
		return "", "", ErrNoTVDB
	}
	wanted := map[int]bool{}
	for _, n := range req.Seasons {
		wanted[n] = true
	}
	tvdb := strconv.Itoa(req.TvdbID)
	var existing []map[string]any
	if err := s.do(ctx, http.MethodGet, "/api/v3/series?tvdbId="+url.QueryEscape(tvdb), nil, &existing); err != nil {
		return "", "", err
	}
	if len(existing) > 0 {
		m := existing[0]
		id := intOf(m["id"])
		if id == 0 {
			return "", "", errors.New("Sonarr gave an unexpected answer")
		}
		monitorSeasons(m, wanted)
		m["monitored"] = true
		if err := s.do(ctx, http.MethodPut, "/api/v3/series/"+strconv.Itoa(id), m, nil); err != nil {
			return "", "", err
		}
		if o.search() {
			for _, n := range req.Seasons {
				if err := s.command(ctx, map[string]any{"name": "SeasonSearch", "seriesId": id, "seasonNumber": n}); err != nil {
					return "", "", err
				}
			}
		}
		return strconv.Itoa(id), "Already in Sonarr; requested seasons monitored and searched", nil
	}
	if o.QualityProfileID == 0 || o.RootFolder == "" {
		return "", "", errors.New("choose a quality profile and a root folder for this Sonarr server first")
	}
	var found []map[string]any
	if err := s.do(ctx, http.MethodGet, "/api/v3/series/lookup?term="+url.QueryEscape("tvdb:"+tvdb), nil, &found); err != nil {
		return "", "", err
	}
	var m map[string]any
	for _, f := range found {
		if intOf(f["tvdbId"]) == req.TvdbID {
			m = f
			break
		}
	}
	if m == nil {
		return "", "", fmt.Errorf("Sonarr could not find TheTVDB show %d", req.TvdbID)
	}
	if o.LanguageProfileID == 0 {
		// Sonarr 3 needs one; Sonarr 4 ignores it.
		if v, err := s.version(ctx); err == nil && s.isV3(v) {
			var lp []struct {
				ID int `json:"id"`
			}
			if err := s.do(ctx, http.MethodGet, "/api/v3/languageprofile", nil, &lp); err == nil && len(lp) > 0 {
				o.LanguageProfileID = lp[0].ID
			}
		}
	}
	seriesType := o.SeriesType
	if seriesType == "" {
		seriesType = "standard"
	}
	tags := o.Tags
	if tags == nil {
		tags = []int{}
	}
	monitorSeasons(m, wanted)
	m["qualityProfileId"] = o.QualityProfileID
	if o.LanguageProfileID != 0 {
		m["languageProfileId"] = o.LanguageProfileID
	}
	m["rootFolderPath"] = o.RootFolder
	m["seasonFolder"] = o.seasonFolders()
	m["seriesType"] = seriesType
	m["monitored"] = true
	m["tags"] = tags
	m["addOptions"] = map[string]any{"ignoreEpisodesWithFiles": true, "searchForMissingEpisodes": o.search()}
	delete(m, "id")
	var added map[string]any
	if err := s.do(ctx, http.MethodPost, "/api/v3/series", m, &added); err != nil {
		return "", "", err
	}
	id := intOf(added["id"])
	if id == 0 {
		return "", "", errors.New("Sonarr did not say what id it gave the show")
	}
	detail := "Added to Sonarr"
	if o.search() {
		detail += " and searching"
	}
	return strconv.Itoa(id), detail, nil
}

// monitorSeasons turns on the wanted seasons, leaving others as they are
// (an existing show keeps the seasons someone asked for before).
func monitorSeasons(m map[string]any, wanted map[int]bool) {
	seasons, _ := m["seasons"].([]any)
	have := map[int]bool{}
	for _, raw := range seasons {
		se, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		n := intOf(se["seasonNumber"])
		have[n] = true
		if wanted[n] {
			se["monitored"] = true
		} else if _, set := se["monitored"]; !set || m["id"] == nil {
			se["monitored"] = false // a new show: only what was asked for
		}
	}
	for n := range wanted {
		if !have[n] {
			seasons = append(seasons, map[string]any{"seasonNumber": n, "monitored": true})
		}
	}
	m["seasons"] = seasons
}

func (s *Sonarr) Status(ctx context.Context, ref string, req Request) (Status, error) {
	if _, err := strconv.Atoi(ref); err != nil {
		return Status{}, fmt.Errorf("bad Sonarr id %q", ref)
	}
	var m struct {
		Seasons []struct {
			SeasonNumber int `json:"seasonNumber"`
			Statistics   struct {
				EpisodeFileCount int `json:"episodeFileCount"`
				EpisodeCount     int `json:"episodeCount"`
			} `json:"statistics"`
		} `json:"seasons"`
	}
	if err := s.do(ctx, http.MethodGet, "/api/v3/series/"+ref, nil, &m); err != nil {
		if errors.Is(err, ErrNotFound) {
			return Status{State: "missing", Detail: "No longer in Sonarr"}, nil
		}
		return Status{}, err
	}
	wanted := map[int]bool{}
	for _, n := range req.Seasons {
		wanted[n] = true
	}
	files, episodes := 0, 0
	for _, se := range m.Seasons {
		if len(wanted) == 0 || wanted[se.SeasonNumber] {
			files += se.Statistics.EpisodeFileCount
			episodes += se.Statistics.EpisodeCount
		}
	}
	var queue []queueItem
	if err := s.do(ctx, http.MethodGet, "/api/v3/queue/details?seriesId="+ref, nil, &queue); err == nil {
		if d, ok := queueProgress(queue); ok {
			if episodes > 0 {
				d += fmt.Sprintf(" (%d of %d episodes downloaded)", files, episodes)
			}
			return Status{State: "downloading", Detail: d}, nil
		}
	}
	switch {
	case episodes > 0 && files >= episodes:
		return Status{State: "downloaded", Detail: fmt.Sprintf("All %d episodes downloaded", episodes)}, nil
	case files > 0:
		return Status{State: "sent", Detail: fmt.Sprintf("%d of %d episodes downloaded", files, episodes)}, nil
	}
	return Status{State: "sent", Detail: "Waiting for releases"}, nil
}
