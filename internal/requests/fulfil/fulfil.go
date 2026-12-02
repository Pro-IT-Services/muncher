// Package fulfil hands approved requests to the tools that get the media:
// Radarr for movies, Sonarr for shows, or any program behind a webhook.
// Muncher never downloads anything itself.
package fulfil

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Errors shown to admins.
var (
	ErrAuth     = errors.New("the API key was not accepted")
	ErrNotFound = errors.New("not found")
	// ErrNoTVDB means a show has no TheTVDB id, which Sonarr needs.
	ErrNoTVDB = errors.New("TMDb knows no TheTVDB id for this show, which Sonarr needs")
)

// Options are a target's settings: where and how new titles are added.
type Options struct {
	QualityProfileID  int    `json:"qualityProfileId,omitempty"`
	RootFolder        string `json:"rootFolder,omitempty"`
	Tags              []int  `json:"tags,omitempty"`
	LanguageProfileID int    `json:"languageProfileId,omitempty"` // Sonarr v3 only
	// Radarr: announced, inCinemas or released.
	MinimumAvailability string `json:"minimumAvailability,omitempty"`
	// Sonarr: standard, daily or anime.
	SeriesType    string `json:"seriesType,omitempty"`
	SeasonFolders *bool  `json:"seasonFolders,omitempty"`
	// Search starts a search for the title as soon as it is added.
	Search *bool `json:"search,omitempty"`
}

// Merge returns o with the fields set in over replacing its own.
func (o Options) Merge(over Options) Options {
	if over.QualityProfileID != 0 {
		o.QualityProfileID = over.QualityProfileID
	}
	if over.RootFolder != "" {
		o.RootFolder = over.RootFolder
	}
	if over.Tags != nil {
		o.Tags = over.Tags
	}
	if over.LanguageProfileID != 0 {
		o.LanguageProfileID = over.LanguageProfileID
	}
	if over.MinimumAvailability != "" {
		o.MinimumAvailability = over.MinimumAvailability
	}
	if over.SeriesType != "" {
		o.SeriesType = over.SeriesType
	}
	if over.SeasonFolders != nil {
		o.SeasonFolders = over.SeasonFolders
	}
	if over.Search != nil {
		o.Search = over.Search
	}
	return o
}

func (o Options) search() bool        { return o.Search == nil || *o.Search }
func (o Options) seasonFolders() bool { return o.SeasonFolders == nil || *o.SeasonFolders }

// Request is what a target is asked to get.
type Request struct {
	ID          string `json:"id"`
	MediaType   string `json:"mediaType"` // movie or show
	TmdbID      int    `json:"tmdbId"`
	TvdbID      int    `json:"tvdbId,omitempty"`
	ImdbID      string `json:"imdbId,omitempty"`
	Title       string `json:"title"`
	Year        int    `json:"year,omitempty"`
	Seasons     []int  `json:"seasons,omitempty"`
	Is4K        bool   `json:"is4k"`
	RequestedBy string `json:"requestedBy,omitempty"`
}

// Choice is one entry in a list the admin picks from.
type Choice struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Extra string `json:"extra,omitempty"` // free space of a root folder …
}

// Info describes a reachable target and what can be chosen on it.
type Info struct {
	Version          string   `json:"version"`
	QualityProfiles  []Choice `json:"qualityProfiles"`
	RootFolders      []Choice `json:"rootFolders"`
	Tags             []Choice `json:"tags"`
	LanguageProfiles []Choice `json:"languageProfiles,omitempty"`
}

// Status is what a target reports about a title it was given.
type Status struct {
	State  string // sent, downloading, downloaded, missing
	Detail string
}

// Target receives approved requests.
type Target interface {
	// Info checks the connection and lists profiles, folders and tags.
	Info(ctx context.Context) (*Info, error)
	// Send adds the title (or, if already there, makes sure it is wanted)
	// and returns the target's id for it.
	Send(ctx context.Context, r Request, o Options) (ref, detail string, err error)
	// Status reports progress for a title sent earlier.
	Status(ctx context.Context, ref string, r Request) (Status, error)
}

// Config describes a target to connect to.
type Config struct {
	Kind    string // radarr, sonarr, webhook
	BaseURL string
	Secret  string // API key, or webhook signing secret
	Client  *http.Client
}

// New returns the target for a configuration.
func New(c Config) (Target, error) {
	base, err := CheckURL(c.BaseURL)
	if err != nil {
		return nil, err
	}
	hc := c.Client
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	a := &arr{base: base, key: c.Secret, http: hc}
	switch c.Kind {
	case "radarr":
		a.name = "Radarr"
		return &Radarr{a}, nil
	case "sonarr":
		a.name = "Sonarr"
		return &Sonarr{a}, nil
	case "webhook":
		return &Webhook{URL: base, Secret: c.Secret, http: hc}, nil
	}
	return nil, fmt.Errorf("unknown kind %q", c.Kind)
}

// CheckURL validates a base URL and returns it without a trailing slash.
func CheckURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("the address must be an http:// or https:// URL")
	}
	if u.User != nil {
		return "", errors.New("put credentials in the API key field, not in the address")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the address must not have a query or fragment")
	}
	return strings.TrimSuffix(u.String(), "/"), nil
}

// ── the shared *arr client ───────────────────────────────────────────────

type arr struct {
	name string
	base string
	key  string
	http *http.Client
}

// arrError is an answer the server refused, with its own explanation.
type arrError struct {
	status int
	msg    string
}

func (e *arrError) Error() string { return e.msg }

func (a *arr) do(ctx context.Context, method, path string, body, dst any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("X-Api-Key", a.key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("could not reach %s: %w", a.name, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%s: %w", a.name, ErrAuth)
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%s %s: %w", a.name, path, ErrNotFound)
	case resp.StatusCode >= 300:
		return &arrError{resp.StatusCode, fmt.Sprintf("%s answered HTTP %d%s", a.name, resp.StatusCode, arrMessage(b))}
	}
	if dst == nil {
		return nil
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return fmt.Errorf("%s gave an unexpected answer (is this really %s?)", a.name, a.name)
	}
	return nil
}

// arrMessage pulls the explanation out of an error answer: a list of
// validation failures, or an object with a message.
func arrMessage(b []byte) string {
	var list []struct {
		ErrorMessage string `json:"errorMessage"`
	}
	if json.Unmarshal(b, &list) == nil && len(list) > 0 && list[0].ErrorMessage != "" {
		return ": " + list[0].ErrorMessage
	}
	var obj struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(b, &obj) == nil && obj.Message != "" {
		return ": " + obj.Message
	}
	return ""
}

func (a *arr) version(ctx context.Context) (string, error) {
	var st struct {
		AppName string `json:"appName"`
		Version string `json:"version"`
	}
	if err := a.do(ctx, http.MethodGet, "/api/v3/system/status", nil, &st); err != nil {
		return "", err
	}
	if st.Version == "" {
		return "", fmt.Errorf("%s gave an unexpected answer (is this really %s?)", a.name, a.name)
	}
	return st.Version, nil
}

func (a *arr) info(ctx context.Context) (*Info, error) {
	v, err := a.version(ctx)
	if err != nil {
		return nil, err
	}
	out := &Info{Version: a.name + " " + v, QualityProfiles: []Choice{}, RootFolders: []Choice{}, Tags: []Choice{}}
	var profiles []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	if err := a.do(ctx, http.MethodGet, "/api/v3/qualityprofile", nil, &profiles); err != nil {
		return nil, err
	}
	for _, p := range profiles {
		out.QualityProfiles = append(out.QualityProfiles, Choice{ID: p.ID, Name: p.Name})
	}
	var roots []struct {
		ID        int    `json:"id"`
		Path      string `json:"path"`
		FreeSpace int64  `json:"freeSpace"`
	}
	if err := a.do(ctx, http.MethodGet, "/api/v3/rootfolder", nil, &roots); err != nil {
		return nil, err
	}
	for _, r := range roots {
		out.RootFolders = append(out.RootFolders, Choice{ID: r.ID, Name: r.Path, Extra: humanBytes(r.FreeSpace) + " free"})
	}
	var tags []struct {
		ID    int    `json:"id"`
		Label string `json:"label"`
	}
	if err := a.do(ctx, http.MethodGet, "/api/v3/tag", nil, &tags); err != nil {
		return nil, err
	}
	for _, t := range tags {
		out.Tags = append(out.Tags, Choice{ID: t.ID, Name: t.Label})
	}
	return out, nil
}

func (a *arr) command(ctx context.Context, body map[string]any) error {
	return a.do(ctx, http.MethodPost, "/api/v3/command", body, nil)
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// queueProgress sums a download queue into a short description.
func queueProgress(items []queueItem) (string, bool) {
	if len(items) == 0 {
		return "", false
	}
	var size, left float64
	for _, q := range items {
		size += q.Size
		left += q.SizeLeft
	}
	what := "Downloading"
	if len(items) > 1 {
		what = fmt.Sprintf("Downloading %d files", len(items))
	}
	if size > 0 {
		return fmt.Sprintf("%s, %.0f%% done", what, 100*(size-left)/size), true
	}
	return what, true
}

type queueItem struct {
	Size     float64 `json:"size"`
	SizeLeft float64 `json:"sizeleft"`
}
