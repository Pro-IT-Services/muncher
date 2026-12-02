package requests

import (
	"context"
	"strconv"
	"strings"

	"muncher/internal/domain"
	"muncher/internal/metadata"
)

// Mark says what the server already knows about a TMDb title, from one
// user's point of view.
type Mark struct {
	// ItemID is the library item, when the user may see it.
	ItemID string `json:"itemId,omitempty"`
	// Library is "available", "partial" (some seasons) or "" (not here).
	Library string `json:"library,omitempty"`
	// RequestID and RequestStatus describe the request most worth showing:
	// the user's own, else anyone's still open.
	RequestID     string `json:"requestId,omitempty"`
	RequestStatus string `json:"requestStatus,omitempty"`
}

// Card is a Discover result with its mark.
type Card struct {
	metadata.DiscoverItem
	Mark
}

// Page is one page of Discover results.
type Page struct {
	Page       int    `json:"page"`
	TotalPages int    `json:"totalPages"`
	Results    []Card `json:"results"`
}

// mark works out a title's mark for user u.
func (s *Service) mark(ctx context.Context, u *domain.User, mediaType string, tmdbID int) (Mark, error) {
	var m Mark
	r := &domain.Request{MediaType: mediaType, TmdbID: tmdbID}
	item, ok, err := s.inLibrary(ctx, r)
	if err != nil {
		return m, err
	}
	if ok {
		m.Library = domain.RequestAvailable
		if vis, err := s.Store.Items().Visible(ctx, u.ID, item); err == nil && vis {
			m.ItemID = item
		}
	}
	reqs, err := s.Store.Requests().List(ctx, domain.RequestFilter{MediaType: mediaType, TmdbID: tmdbID, Limit: 50})
	if err != nil {
		return m, err
	}
	for _, q := range reqs {
		mine := q.RequestedBy == u.ID
		if q.Is4K && !mine {
			continue
		}
		if mine || domain.RequestOpen(q.Status) {
			if m.RequestID == "" || mine {
				m.RequestID, m.RequestStatus = q.ID, q.Status
			}
			if mine {
				break
			}
		}
	}
	return m, nil
}

func (s *Service) cards(ctx context.Context, u *domain.User, items []metadata.DiscoverItem) ([]Card, error) {
	out := make([]Card, 0, len(items))
	for _, it := range items {
		m, err := s.mark(ctx, u, it.MediaType, it.TmdbID)
		if err != nil {
			return nil, err
		}
		out = append(out, Card{it, m})
	}
	return out, nil
}

// Discover returns a page of a TMDb list, or of a search when query is set.
func (s *Service) Discover(ctx context.Context, u *domain.User, list, query string, page int) (*Page, error) {
	client, _, err := s.client(ctx)
	if err != nil {
		return nil, err
	}
	var p *metadata.DiscoverPage
	if q := strings.TrimSpace(query); q != "" {
		if len(q) > 200 {
			return nil, ErrBadInput
		}
		p, err = client.SearchAll(ctx, q, page)
	} else {
		p, err = client.List(ctx, list, page)
	}
	if err != nil {
		return nil, err
	}
	cards, err := s.cards(ctx, u, p.Results)
	if err != nil {
		return nil, err
	}
	return &Page{Page: p.Page, TotalPages: p.TotalPages, Results: cards}, nil
}

// SeasonView is one season of a show on its Discover page.
type SeasonView struct {
	Number       int    `json:"number"`
	Name         string `json:"name"`
	AirDate      string `json:"airDate,omitempty"`
	EpisodeCount int    `json:"episodeCount"`
	// Here is how many of its episodes the library has.
	Here int `json:"here"`
	// Status: "available", "partial", a request status, or "".
	Status string `json:"status,omitempty"`
}

// CastView is one actor.
type CastView struct {
	Name       string `json:"name"`
	Character  string `json:"character,omitempty"`
	ProfileURL string `json:"profileUrl,omitempty"`
}

// Title is a movie or show as Discover shows it, whether the server has it
// or not.
type Title struct {
	MediaType     string         `json:"mediaType"`
	TmdbID        int            `json:"tmdbId"`
	Title         string         `json:"title"`
	OriginalTitle string         `json:"originalTitle,omitempty"`
	Year          int            `json:"year,omitempty"`
	ReleaseDate   string         `json:"releaseDate,omitempty"`
	Overview      string         `json:"overview,omitempty"`
	Tagline       string         `json:"tagline,omitempty"`
	RuntimeMin    int            `json:"runtimeMin,omitempty"`
	Genres        []string       `json:"genres"`
	Rating        float64        `json:"rating,omitempty"`
	ContentRating string         `json:"contentRating,omitempty"`
	Status        string         `json:"status,omitempty"`
	PosterURL     string         `json:"posterUrl,omitempty"`
	BackdropURL   string         `json:"backdropUrl,omitempty"`
	Cast          []CastView     `json:"cast"`
	Seasons       []SeasonView   `json:"seasons,omitempty"`
	Recommended   []Card         `json:"recommended"`
	Requests      []*RequestView `json:"requests"`
	Mark
}

// Title returns the Discover page of one movie or show.
func (s *Service) Title(ctx context.Context, u *domain.User, mediaType string, tmdbID int) (*Title, error) {
	client, _, err := s.client(ctx)
	if err != nil {
		return nil, err
	}
	var m *metadata.ItemMeta
	if mediaType == domain.MediaMovie {
		m, err = client.Movie(ctx, strconv.Itoa(tmdbID))
	} else {
		m, err = client.Show(ctx, strconv.Itoa(tmdbID))
	}
	if err != nil {
		return nil, s.tmdbErr(err)
	}
	t := &Title{MediaType: mediaType, TmdbID: tmdbID, Title: m.Title, OriginalTitle: m.OriginalTitle, Year: m.Year,
		ReleaseDate: m.ReleaseDate, Overview: m.Overview, Tagline: m.Tagline, RuntimeMin: m.RuntimeMin, Genres: m.Genres,
		Rating: m.Rating, ContentRating: m.ContentRating, Status: m.Status, Cast: []CastView{}, Recommended: []Card{},
		Requests: []*RequestView{}}
	if t.Genres == nil {
		t.Genres = []string{}
	}
	if t.OriginalTitle == t.Title {
		t.OriginalTitle = ""
	}
	for _, im := range m.Images {
		switch {
		case im.Kind == "poster" && t.PosterURL == "":
			t.PosterURL = im.URL
		case im.Kind == "backdrop" && t.BackdropURL == "":
			t.BackdropURL = im.URL
		}
	}
	for _, c := range m.Credits {
		if c.Role == "actor" && len(t.Cast) < 12 {
			t.Cast = append(t.Cast, CastView{c.Name, c.Character, c.ProfileURL})
		}
	}
	if t.Mark, err = s.mark(ctx, u, mediaType, tmdbID); err != nil {
		return nil, err
	}
	reqs, err := s.Store.Requests().List(ctx, domain.RequestFilter{MediaType: mediaType, TmdbID: tmdbID, Limit: 50})
	if err != nil {
		return nil, err
	}
	for _, q := range reqs {
		if u.Role.IsAdmin() || q.RequestedBy == u.ID {
			v, err := s.View(ctx, q, u)
			if err != nil {
				return nil, err
			}
			t.Requests = append(t.Requests, v)
		}
	}
	if mediaType == domain.MediaShow {
		here := map[int]int{}
		if item, ok, err := s.inLibrary(ctx, &domain.Request{MediaType: mediaType, TmdbID: tmdbID}); err != nil {
			return nil, err
		} else if ok {
			if here, err = s.episodesHere(ctx, item); err != nil {
				return nil, err
			}
		}
		requested := map[int]string{}
		for _, q := range reqs {
			if q.Is4K || !(domain.RequestOpen(q.Status) || q.Status == domain.RequestAvailable) {
				continue
			}
			for _, se := range q.Seasons {
				if se.Status != domain.RequestDeclined {
					requested[se.Number] = se.Status
				}
			}
		}
		cache := airedCache{}
		partial := false
		for _, se := range m.Seasons {
			v := SeasonView{Number: se.Number, Name: se.Name, AirDate: se.AirDate, EpisodeCount: se.EpisodeCount, Here: here[se.Number]}
			if st := seasonState(v.Here, s.aired(ctx, tmdbID, se.Number, cache)); st != "" {
				v.Status = st
			} else {
				v.Status = requested[se.Number]
			}
			if se.Number > 0 && v.Status != domain.RequestAvailable && v.Here > 0 {
				partial = true
			}
			if se.Number > 0 && v.Here == 0 && t.Mark.Library != "" && v.Status == "" {
				partial = true
			}
			t.Seasons = append(t.Seasons, v)
		}
		if partial && t.Mark.Library == domain.RequestAvailable {
			t.Mark.Library = domain.RequestPartial
		}
	}
	if rec, err := client.Recommendations(ctx, mediaType, tmdbID); err == nil {
		if len(rec) > 12 {
			rec = rec[:12]
		}
		if t.Recommended, err = s.cards(ctx, u, rec); err != nil {
			return nil, err
		}
	}
	return t, nil
}
