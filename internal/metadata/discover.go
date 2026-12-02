package metadata

import (
	"context"
	"errors"
	"net/url"
	"strconv"
)

// DiscoverItem is one title in a TMDb list.
type DiscoverItem struct {
	MediaType     string  `json:"mediaType"` // movie or show
	TmdbID        int     `json:"tmdbId"`
	Title         string  `json:"title"`
	OriginalTitle string  `json:"originalTitle,omitempty"`
	Year          int     `json:"year,omitempty"`
	Date          string  `json:"date,omitempty"` // release or first air date
	Overview      string  `json:"overview,omitempty"`
	PosterURL     string  `json:"posterUrl,omitempty"`
	BackdropURL   string  `json:"backdropUrl,omitempty"`
	Rating        float64 `json:"rating,omitempty"`
	Votes         int     `json:"votes,omitempty"`
}

// DiscoverPage is one page of a TMDb list.
type DiscoverPage struct {
	Page       int
	TotalPages int
	Results    []DiscoverItem
}

// Discover lists, by name.
const (
	ListTrending      = "trending"
	ListPopularMovies = "movies"
	ListPopularShows  = "shows"
	ListUpcoming      = "upcoming"
	ListTopMovies     = "top-movies"
	ListTopShows      = "top-shows"
	ListAiring        = "airing"
)

// ErrUnknownList is returned for a list name Discover does not know.
var ErrUnknownList = errors.New("unknown list")

type tmdbListItem struct {
	tmdbSearchResult
	MediaType    string  `json:"media_type"`
	BackdropPath string  `json:"backdrop_path"`
	VoteAverage  float64 `json:"vote_average"`
	VoteCount    int     `json:"vote_count"`
	Adult        bool    `json:"adult"`
}

type tmdbList struct {
	Page       int            `json:"page"`
	TotalPages int            `json:"total_pages"`
	Results    []tmdbListItem `json:"results"`
}

// List returns a page of one of the Discover lists.
func (t *TMDb) List(ctx context.Context, list string, page int) (*DiscoverPage, error) {
	q := url.Values{"language": {t.language}, "page": {strconv.Itoa(max(1, min(page, 500)))}}
	var path, kind string
	switch list {
	case ListTrending:
		path = "/trending/all/week"
	case ListPopularMovies:
		path, kind = "/movie/popular", "movie"
		q.Set("region", t.country)
	case ListPopularShows:
		path, kind = "/tv/popular", "tv"
	case ListUpcoming:
		path, kind = "/movie/upcoming", "movie"
		q.Set("region", t.country)
	case ListTopMovies:
		path, kind = "/movie/top_rated", "movie"
	case ListTopShows:
		path, kind = "/tv/top_rated", "tv"
	case ListAiring:
		path, kind = "/tv/on_the_air", "tv"
	default:
		return nil, ErrUnknownList
	}
	return t.listPage(ctx, path, q, kind)
}

// SearchAll searches movies and shows together (people are left out).
func (t *TMDb) SearchAll(ctx context.Context, query string, page int) (*DiscoverPage, error) {
	q := url.Values{"query": {query}, "language": {t.language}, "include_adult": {"false"},
		"page": {strconv.Itoa(max(1, min(page, 500)))}}
	return t.listPage(ctx, "/search/multi", q, "")
}

// Recommendations lists titles TMDb suggests for a movie ("movie") or show ("show").
func (t *TMDb) Recommendations(ctx context.Context, mediaType string, id int) ([]DiscoverItem, error) {
	kind := "movie"
	if mediaType == "show" {
		kind = "tv"
	}
	p, err := t.listPage(ctx, "/"+kind+"/"+strconv.Itoa(id)+"/recommendations", url.Values{"language": {t.language}}, kind)
	if err != nil {
		return nil, err
	}
	return p.Results, nil
}

func (t *TMDb) listPage(ctx context.Context, path string, q url.Values, kind string) (*DiscoverPage, error) {
	var l tmdbList
	if err := t.get(ctx, path, q, &l); err != nil {
		return nil, err
	}
	out := &DiscoverPage{Page: l.Page, TotalPages: min(l.TotalPages, 500), Results: []DiscoverItem{}}
	for _, r := range l.Results {
		mt := r.MediaType
		if mt == "" {
			mt = kind
		}
		if r.Adult || (mt != "movie" && mt != "tv") {
			continue
		}
		c := t.candidate(r.tmdbSearchResult)
		it := DiscoverItem{MediaType: "movie", TmdbID: r.ID, Title: c.Title, OriginalTitle: c.OriginalTitle, Year: c.Year,
			Date: r.ReleaseDate, Overview: r.Overview, PosterURL: t.img("w342", r.PosterPath),
			BackdropURL: t.img("w780", r.BackdropPath), Rating: r.VoteAverage, Votes: r.VoteCount}
		if mt == "tv" {
			it.MediaType, it.Date = "show", r.FirstAirDate
		}
		out.Results = append(out.Results, it)
	}
	return out, nil
}
