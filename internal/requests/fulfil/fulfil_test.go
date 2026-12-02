package fulfil_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"muncher/internal/requests/fulfil"
	"muncher/internal/requests/fulfil/arrfake"
)

var bg = context.Background()

func target(t *testing.T, kind, url, key string) fulfil.Target {
	t.Helper()
	tg, err := fulfil.New(fulfil.Config{Kind: kind, BaseURL: url, Secret: key})
	if err != nil {
		t.Fatal(err)
	}
	return tg
}

func TestRadarr(t *testing.T) {
	fake := arrfake.New("radarr", "k")
	srv := httptest.NewServer(fake)
	defer srv.Close()

	if _, err := target(t, "radarr", srv.URL, "wrong").Info(bg); !errors.Is(err, fulfil.ErrAuth) {
		t.Fatalf("bad key: %v", err)
	}
	r := target(t, "radarr", srv.URL+"/", "k")
	info, err := r.Info(bg)
	if err != nil {
		t.Fatal(err)
	}
	if info.Version != "Radarr 5.2.6" || len(info.QualityProfiles) != 2 || info.RootFolders[0].Name != "/data/movies" ||
		!strings.Contains(info.RootFolders[0].Extra, "GiB free") || info.Tags[0].Name != "muncher" {
		t.Fatalf("info: %+v", info)
	}

	req := fulfil.Request{MediaType: "movie", TmdbID: 348, Title: "Alien", Year: 1979}
	if _, _, err := r.Send(bg, req, fulfil.Options{}); err == nil || !strings.Contains(err.Error(), "quality profile") {
		t.Fatalf("no profile: %v", err)
	}
	ref, detail, err := r.Send(bg, req, fulfil.Options{QualityProfileID: 4, RootFolder: "/data/movies", Tags: []int{2}})
	if err != nil {
		t.Fatal(err)
	}
	m := fake.Movies[1]
	if ref != "1" || detail != "Added to Radarr and searching" || m["qualityProfileId"] != 4.0 || m["rootFolderPath"] != "/data/movies" ||
		m["monitored"] != true || m["minimumAvailability"] != "released" ||
		m["addOptions"].(map[string]any)["searchForMovie"] != true {
		t.Fatalf("added: %s %s %v", ref, detail, m)
	}
	st, err := r.Status(bg, ref, req)
	if err != nil || st.State != "sent" {
		t.Fatalf("status: %+v %v", st, err)
	}
	fake.SetQueue(1, 1000, 250)
	if st, _ = r.Status(bg, ref, req); st.State != "downloading" || st.Detail != "Downloading, 75% done" {
		t.Fatalf("downloading: %+v", st)
	}
	fake.SetDownloaded(1)
	fake.Queue[1] = nil
	if st, _ = r.Status(bg, ref, req); st.State != "downloaded" {
		t.Fatalf("downloaded: %+v", st)
	}
	if st, _ = r.Status(bg, "99", req); st.State != "missing" {
		t.Fatalf("missing: %+v", st)
	}

	// Already in Radarr but not monitored: monitored again and searched.
	fake.Movies[1]["monitored"], fake.Movies[1]["hasFile"] = false, false
	no := false
	ref2, detail, err := r.Send(bg, req, fulfil.Options{Search: &no})
	if err != nil || ref2 != "1" || fake.Movies[1]["monitored"] != true || len(fake.Commands) != 0 {
		t.Fatalf("existing: %s %s %v %v", ref2, detail, err, fake.Commands)
	}
	if _, _, err := r.Send(bg, req, fulfil.Options{}); err != nil || len(fake.Commands) != 1 || fake.Commands[0]["name"] != "MoviesSearch" {
		t.Fatalf("search: %v %v", err, fake.Commands)
	}
}

func TestSonarr(t *testing.T) {
	for _, version := range []string{"4.0.5", "3.0.10"} {
		fake := arrfake.New("sonarr", "k")
		fake.Version = version
		srv := httptest.NewServer(fake)
		s := target(t, "sonarr", srv.URL, "k")
		info, err := s.Info(bg)
		if err != nil {
			t.Fatal(err)
		}
		if (version[0] == '3') != (len(info.LanguageProfiles) == 1) {
			t.Fatalf("%s: language profiles %v", version, info.LanguageProfiles)
		}
		req := fulfil.Request{MediaType: "show", TmdbID: 1396, Title: "Breaking Bad", Seasons: []int{1, 2}}
		if _, _, err := s.Send(bg, req, fulfil.Options{QualityProfileID: 1, RootFolder: "/data/tv"}); !errors.Is(err, fulfil.ErrNoTVDB) {
			t.Fatalf("no tvdb: %v", err)
		}
		req.TvdbID = 81189
		ref, _, err := s.Send(bg, req, fulfil.Options{QualityProfileID: 1, RootFolder: "/data/tv"})
		if err != nil {
			t.Fatalf("%s: %v", version, err)
		}
		mon := map[int]bool{}
		for _, raw := range fake.Series[1]["seasons"].([]any) {
			se := raw.(map[string]any)
			mon[int(se["seasonNumber"].(float64))] = se["monitored"].(bool)
		}
		if ref != "1" || mon[0] || !mon[1] || !mon[2] || mon[3] || fake.Series[1]["seasonFolder"] != true ||
			fake.Series[1]["seriesType"] != "standard" {
			t.Fatalf("%s: added %v", version, fake.Series[1])
		}
		// Asking for season 3 later monitors it too and searches for it.
		req.Seasons = []int{3}
		if _, _, err := s.Send(bg, req, fulfil.Options{}); err != nil {
			t.Fatal(err)
		}
		for _, raw := range fake.Series[1]["seasons"].([]any) {
			se := raw.(map[string]any)
			if n := se["seasonNumber"].(float64); (n == 1 || n == 3) && se["monitored"] != true {
				t.Fatalf("season %v not monitored after the second request", n)
			}
		}
		if len(fake.Commands) != 1 || fake.Commands[0]["name"] != "SeasonSearch" || fake.Commands[0]["seasonNumber"] != 3.0 {
			t.Fatalf("commands %v", fake.Commands)
		}
		req.Seasons = []int{1, 2, 3}
		if st, _ := s.Status(bg, ref, req); st.State != "sent" || st.Detail != "Waiting for releases" {
			t.Fatalf("status %+v", st)
		}
		fake.SetDownloaded(1)
		if st, _ := s.Status(bg, ref, req); st.State != "downloaded" {
			t.Fatalf("downloaded %+v", st)
		}
		srv.Close()
	}
}

func TestWebhook(t *testing.T) {
	var got []byte
	var sig string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
		sig = r.Header.Get("X-Muncher-Signature")
		if strings.Contains(string(got), `"test"`) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	w := target(t, "webhook", srv.URL+"/hook", "s3cret")
	if _, err := w.Info(bg); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.Send(bg, fulfil.Request{MediaType: "movie", TmdbID: 348, Title: "Alien"}, fulfil.Options{}); err != nil {
		t.Fatal(err)
	}
	var body fulfil.WebhookBody
	if err := json.Unmarshal(got, &body); err != nil || body.Event != "request.approved" || body.Request.TmdbID != 348 {
		t.Fatalf("body %s %v", got, err)
	}
	if sig != fulfil.Sign("s3cret", got) || !strings.HasPrefix(sig, "sha256=") {
		t.Fatalf("signature %q", sig)
	}
	for _, bad := range []string{"ftp://x", "http://user:pw@host", "not a url", "http://host/?q=1"} {
		if _, err := fulfil.New(fulfil.Config{Kind: "webhook", BaseURL: bad}); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
}
