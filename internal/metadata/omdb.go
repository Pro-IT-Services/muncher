package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// ErrOMDbAuth means OMDb rejected the API key.
var ErrOMDbAuth = errors.New("OMDb rejected the API key")

// OMDb fetches scores from IMDb, Rotten Tomatoes and Metacritic through
// omdbapi.com. Free keys allow 1000 requests a day, so answers are cached
// for days. MUNCHER_OMDB_URL points it at a stand-in server.
type OMDb struct {
	key   string
	base  string
	http  *http.Client
	cache db.Cache
}

// NewOMDb returns a client; cache may be nil.
func NewOMDb(key string, cache db.Cache) *OMDb {
	base := "https://www.omdbapi.com"
	if v := os.Getenv("MUNCHER_OMDB_URL"); v != "" {
		base = strings.TrimSuffix(v, "/")
	}
	return &OMDb{key: key, base: base, http: &http.Client{Timeout: 15 * time.Second}, cache: cache}
}

const omdbTTL = 3 * 24 * time.Hour

type omdbAnswer struct {
	Response  string `json:"Response"`
	Error     string `json:"Error"`
	IMDbVotes string `json:"imdbVotes"`
	Ratings   []struct {
		Source string `json:"Source"`
		Value  string `json:"Value"`
	} `json:"Ratings"`
}

// Ratings returns the scores OMDb knows for an IMDb id (none is not an error).
func (o *OMDb) Ratings(ctx context.Context, imdbID string) ([]domain.Rating, error) {
	if o.key == "" || !strings.HasPrefix(imdbID, "tt") {
		return nil, nil
	}
	body, err := o.fetch(ctx, imdbID)
	if err != nil {
		return nil, err
	}
	var a omdbAnswer
	if err := json.Unmarshal(body, &a); err != nil {
		return nil, fmt.Errorf("omdb: %w", err)
	}
	if a.Response != "True" {
		if strings.Contains(strings.ToLower(a.Error), "api key") {
			return nil, ErrOMDbAuth
		}
		return nil, nil // "Movie not found!"
	}
	return parseOMDb(a), nil
}

func (o *OMDb) fetch(ctx context.Context, imdbID string) ([]byte, error) {
	cacheKey := "omdb:" + imdbID
	if o.cache != nil && !isFresh(ctx) {
		if b, ok, err := o.cache.Get(ctx, cacheKey); err == nil && ok {
			return b, nil
		}
	}
	q := url.Values{"i": {imdbID}, "apikey": {o.key}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.base+"/?"+q.Encode(), nil)
	if err != nil {
		return nil, errors.New("omdb: bad request")
	}
	req.Header.Set("User-Agent", "Muncher media server")
	resp, err := o.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the URL holds the key
		}
		return nil, fmt.Errorf("omdb: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrOMDbAuth
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("omdb: HTTP %d", resp.StatusCode)
	}
	if o.cache != nil {
		_ = o.cache.Put(ctx, cacheKey, body, omdbTTL)
	}
	return body, nil
}

// Check verifies the key with a well-known title.
func (o *OMDb) Check(ctx context.Context) error {
	_, err := o.Ratings(Fresh(ctx), "tt0078748")
	return err
}

func parseOMDb(a omdbAnswer) []domain.Rating {
	var out []domain.Rating
	for _, r := range a.Ratings {
		v := strings.TrimSpace(r.Value)
		switch r.Source {
		case "Internet Movie Database":
			num, _, _ := strings.Cut(v, "/")
			if f, err := strconv.ParseFloat(num, 64); err == nil {
				rt := domain.Rating{Source: domain.RatingIMDb, Value: f}
				if n, err := strconv.Atoi(strings.ReplaceAll(a.IMDbVotes, ",", "")); err == nil {
					rt.Votes = &n
				}
				out = append(out, rt)
			}
		case "Rotten Tomatoes":
			if f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64); err == nil {
				out = append(out, domain.Rating{Source: domain.RatingRottenTomatoes, Value: f})
			}
		case "Metacritic":
			num, _, _ := strings.Cut(v, "/")
			if f, err := strconv.ParseFloat(num, 64); err == nil {
				out = append(out, domain.Rating{Source: domain.RatingMetacritic, Value: f})
			}
		}
	}
	return out
}
