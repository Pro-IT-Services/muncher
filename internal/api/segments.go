package api

import (
	"errors"
	"math"
	"net/http"
	"strings"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/jobs"
	"muncher/internal/playback"
)

// Media segments: intros, credits, recaps and previews of a video, found in
// the background (internal/playback/markers) or set by admins. The
// compatible API serves them as Jellyfin's MediaSegments.

// watchedRoutes are the requests of someone watching or listening: they
// pause background analysis (playback.Activity).
var watchedRoutes = map[string]bool{
	"/api/v1/items/{id}/progress":     true,
	"/api/v1/items/{id}/playback":     true,
	"/api/v1/files/{id}/stream":       true,
	"/api/v1/files/{id}/audio":        true,
	"/api/v1/playback/{id}/{name}":    true,
	"/api/v1/cast/{token}/hls/{name}": true,
	"/Videos/{id}/{file}":             true,
	"/Videos/{id}/hls/{sid}/{name}":   true,
	"/Audio/{id}/{file}":              true,
	"/Sessions/Playing":               true,
	"/Sessions/Playing/Progress":      true,
	"/Sessions/Playing/Ping":          true,
}

// watched makes a media route tell background analysis that someone is
// watching, once the request has been let in: a refused one (no sign-in,
// no access) must not hold analysis back.
func (s *server) watched(path string, h http.Handler) http.Handler {
	if !watchedRoutes[path] {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Playback == nil || s.Playback.Activity == nil {
			h.ServeHTTP(w, r)
			return
		}
		h.ServeHTTP(&touchWriter{ResponseWriter: w, touch: s.Playback.Activity.Touch}, r)
	})
}

// touchWriter calls touch when a response starts with a success.
type touchWriter struct {
	http.ResponseWriter
	touch   func()
	started bool
}

func (t *touchWriter) WriteHeader(code int) {
	if !t.started {
		t.started = true
		if code < 400 {
			t.touch()
		}
	}
	t.ResponseWriter.WriteHeader(code)
}

func (t *touchWriter) Write(b []byte) (int, error) {
	if !t.started {
		t.started = true
		t.touch()
	}
	return t.ResponseWriter.Write(b)
}

func (t *touchWriter) Unwrap() http.ResponseWriter { return t.ResponseWriter }

type segmentJSON struct {
	ID         string  `json:"id"`
	Kind       string  `json:"kind"`
	StartMs    int64   `json:"startMs"`
	EndMs      int64   `json:"endMs"`
	Source     string  `json:"source"`
	Confidence float64 `json:"confidence"`
	Detail     string  `json:"detail,omitempty"`
}

// segmentsJSON lists segments; how each was found (which names the admin
// who set it by hand) only for admins.
func segmentsJSON(ms []*domain.Marker, admin bool) []segmentJSON {
	out := []segmentJSON{}
	for _, m := range ms {
		j := segmentJSON{m.ID, m.Kind, m.StartMs, m.EndMs, m.Source, m.Confidence, m.Detail}
		if !admin {
			j.Detail = ""
		}
		out = append(out, j)
	}
	return out
}

// segmentVersion returns the version a request is about: ?versionId= of
// the item, else its first.
func (s *server) segmentVersion(r *http.Request, itemID string) (*domain.Version, error) {
	versions, err := s.Store.Media().ListVersions(r.Context(), itemID)
	if err != nil {
		return nil, err
	}
	want := r.URL.Query().Get("versionId")
	for _, v := range versions {
		if want == "" || v.ID == want {
			return v, nil
		}
	}
	return nil, db.ErrNotFound
}

// getSegments lists an episode's or movie's segments.
func (s *server) getSegments(w http.ResponseWriter, r *http.Request) {
	v, err := s.segmentVersion(r, r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "segments", err)
		return
	}
	ms, err := s.Store.Playback().Markers(r.Context(), v.ID)
	if err != nil {
		s.internalError(w, "segments", err)
		return
	}
	out := map[string]any{"versionId": v.ID, "durationMs": v.DurationMs, "segments": segmentsJSON(ms, s.isAdmin(r)), "analysis": nil}
	if a, err := s.Store.Playback().SegmentAnalysis(r.Context(), v.ID); err == nil {
		out["analysis"] = map[string]any{"analysedAt": a.AnalysedAt, "result": a.Result, "partners": a.Partners}
	}
	writeJSON(w, http.StatusOK, out)
}

// analyseSegments queues an analysis of a library, a title or everything.
func (s *server) analyseSegments(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LibraryID string `json:"libraryId"`
		ItemID    string `json:"itemId"`
		Force     bool   `json:"force"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if s.Runner == nil || s.Playback == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "background jobs are not running")
		return
	}
	t := playback.SegmentTarget{LibraryID: req.LibraryID, ItemID: req.ItemID, Force: req.Force}
	switch {
	case req.ItemID != "":
		it, err := s.Store.Items().Get(r.Context(), req.ItemID)
		if err != nil {
			s.libraryError(w, "analyse segments", err)
			return
		}
		switch it.Kind {
		case domain.ItemShow, domain.ItemSeason, domain.ItemEpisode, domain.ItemMovie, domain.ItemHomeVideo:
		default:
			writeError(w, http.StatusUnprocessableEntity, "invalid", "only shows, seasons, episodes and movies have intros and credits")
			return
		}
		// An admin asking about one title wants it now, watched or not.
		t.Now, t.LibraryID = true, ""
	case req.LibraryID != "":
		if _, err := s.Store.Libraries().Get(r.Context(), req.LibraryID); err != nil {
			s.libraryError(w, "analyse segments", err)
			return
		}
	}
	j, err := s.Playback.QueueSegments(r.Context(), s.Runner, t)
	if err != nil {
		s.internalError(w, "analyse segments", err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": jobs.View(j)})
}

// segmentStatus tells admins what background analysis is doing.
func (s *server) segmentStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.Playback.LoadSettings(r.Context())
	if err != nil {
		s.internalError(w, "segment status", err)
		return
	}
	n, err := s.Store.Playback().CountSegmentAnalyses(r.Context())
	if err != nil {
		s.internalError(w, "segment status", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":        st.Markers,
		"state":          s.Playback.SegmentState(),
		"watching":       s.Playback.Activity != nil && s.Playback.Activity.Watching(),
		"fingerprinting": s.Playback.Markers.Fingerprinting(r.Context()),
		"analysed":       n,
		"autoWorkers":    playback.AutoWorkers(),
	})
}

// ── viewer preferences ──────────────────────────────────────────────────

// Segment actions a viewer chooses per kind.
const (
	SkipAuto = "auto" // skip by itself (when detection is sure)
	SkipAsk  = "ask"  // show a button
	SkipOff  = "off"  // do nothing
)

var segmentKinds = []string{domain.MarkerIntro, domain.MarkerRecap, domain.MarkerCredits, domain.MarkerPreview}

// segmentSkip fills in the defaults: a button for each kind.
func segmentSkip(m map[string]string) map[string]string {
	out := map[string]string{}
	for _, k := range segmentKinds {
		switch m[k] {
		case SkipAuto, SkipAsk, SkipOff:
			out[k] = m[k]
		default:
			out[k] = SkipAsk
		}
	}
	return out
}

func validSegmentSkip(m map[string]string) error {
	for k, v := range m {
		if !slicesContains(segmentKinds, k) {
			return errors.New("segmentSkip kinds are intro, recap, credits and preview")
		}
		if v != SkipAuto && v != SkipAsk && v != SkipOff {
			return errors.New("segmentSkip actions are auto, ask and off")
		}
	}
	return nil
}

func slicesContains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// ── Jellyfin MediaSegments ──────────────────────────────────────────────

// Jellyfin's MediaSegmentType names.
var jfSegmentTypes = map[string]string{
	domain.MarkerIntro: "Intro", domain.MarkerCredits: "Outro", domain.MarkerRecap: "Recap", domain.MarkerPreview: "Preview",
}

type jfSegment struct {
	ID         string `json:"Id"`
	ItemID     string `json:"ItemId"`
	Type       string `json:"Type"`
	StartTicks int64  `json:"StartTicks"`
	EndTicks   int64  `json:"EndTicks"`
}

// jfItemMarkers returns the markers of an item's first version.
func (s *jfServer) jfItemMarkers(w http.ResponseWriter, r *http.Request) (*domain.Item, []*domain.Marker, bool) {
	it, ok := s.visibleItem(w, r, r.PathValue("id"))
	if !ok {
		return nil, nil, false
	}
	versions, err := s.Store.Media().ListVersions(r.Context(), it.ID)
	if err != nil || len(versions) == 0 {
		return it, nil, true
	}
	ms, err := s.Store.Playback().Markers(r.Context(), versions[0].ID)
	if err != nil {
		jfError(w, http.StatusInternalServerError, "segments")
		return nil, nil, false
	}
	return it, ms, true
}

// jfMediaSegments answers GET /MediaSegments/{id}[?includeSegmentTypes=Intro,Outro].
func (s *jfServer) jfMediaSegments(w http.ResponseWriter, r *http.Request) {
	it, ms, ok := s.jfItemMarkers(w, r)
	if !ok {
		return
	}
	want := map[string]bool{}
	for _, v := range r.URL.Query()["includeSegmentTypes"] {
		for _, t := range strings.Split(v, ",") {
			if t = strings.TrimSpace(t); t != "" {
				want[strings.ToLower(t)] = true
			}
		}
	}
	items := []jfSegment{}
	for _, m := range ms {
		t := jfSegmentTypes[m.Kind]
		if t == "" || (len(want) > 0 && !want[strings.ToLower(t)]) {
			continue
		}
		items = append(items, jfSegment{ID: jfID(m.ID), ItemID: jfID(it.ID), Type: t, StartTicks: m.StartMs * 10_000, EndTicks: m.EndMs * 10_000})
	}
	jfJSON(w, http.StatusOK, map[string]any{"Items": items, "TotalRecordCount": len(items), "StartIndex": 0})
}

// The intro-skipper plugin's own endpoints, which some apps still call.
type jfIntro struct {
	EpisodeID        string  `json:"EpisodeId"`
	Valid            bool    `json:"Valid"`
	IntroStart       float64 `json:"IntroStart"`
	IntroEnd         float64 `json:"IntroEnd"`
	ShowSkipPromptAt float64 `json:"ShowSkipPromptAt"`
	HideSkipPromptAt float64 `json:"HideSkipPromptAt"`
}

func jfIntroOf(itemID string, m *domain.Marker) jfIntro {
	if m == nil {
		return jfIntro{EpisodeID: jfID(itemID)}
	}
	start, end := float64(m.StartMs)/1000, float64(m.EndMs)/1000
	return jfIntro{EpisodeID: jfID(itemID), Valid: true, IntroStart: start, IntroEnd: end,
		ShowSkipPromptAt: math.Max(0, start-5), HideSkipPromptAt: math.Min(end, start+10)}
}

func markerOf(ms []*domain.Marker, kind string) *domain.Marker {
	for _, m := range ms {
		if m.Kind == kind {
			return m
		}
	}
	return nil
}

// jfIntroTimestamps answers GET /Episode/{id}/IntroTimestamps[/v1].
func (s *jfServer) jfIntroTimestamps(w http.ResponseWriter, r *http.Request) {
	it, ms, ok := s.jfItemMarkers(w, r)
	if !ok {
		return
	}
	m := markerOf(ms, domain.MarkerIntro)
	if m == nil {
		jfError(w, http.StatusNotFound, "No intro")
		return
	}
	jfJSON(w, http.StatusOK, jfIntroOf(it.ID, m))
}

// jfIntroSkipperSegments answers GET /Episode/{id}/IntroSkipperSegments.
func (s *jfServer) jfIntroSkipperSegments(w http.ResponseWriter, r *http.Request) {
	it, ms, ok := s.jfItemMarkers(w, r)
	if !ok {
		return
	}
	jfJSON(w, http.StatusOK, map[string]jfIntro{
		"Introduction": jfIntroOf(it.ID, markerOf(ms, domain.MarkerIntro)),
		"Credits":      jfIntroOf(it.ID, markerOf(ms, domain.MarkerCredits)),
	})
}
