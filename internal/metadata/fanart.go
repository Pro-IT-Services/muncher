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
	"sort"
	"strconv"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// ErrFanartAuth means fanart.tv rejected the API key.
var ErrFanartAuth = errors.New("fanart.tv rejected the API key")

// Fanart fetches logos, banners and landscape art from fanart.tv. Movies
// are looked up by TMDb id, shows by TheTVDB id. MUNCHER_FANART_URL points
// it at a stand-in server.
type Fanart struct {
	key   string
	base  string
	http  *http.Client
	cache db.Cache
}

// NewFanart returns a client; cache may be nil.
func NewFanart(key string, cache db.Cache) *Fanart {
	base := "https://webservice.fanart.tv/v3"
	if v := os.Getenv("MUNCHER_FANART_URL"); v != "" {
		base = strings.TrimSuffix(v, "/")
	}
	return &Fanart{key: key, base: base, http: &http.Client{Timeout: 20 * time.Second}, cache: cache}
}

// FanartHosts are the hosts fanart.tv images are downloaded from.
func FanartHosts() []string {
	hosts := []string{"assets.fanart.tv"}
	if v := os.Getenv("MUNCHER_FANART_URL"); v != "" {
		if u, err := url.Parse(v); err == nil && u.Host != "" {
			hosts = append(hosts, u.Host)
		}
	}
	return hosts
}

const fanartTTL = 7 * 24 * time.Hour

type fanartImage struct {
	URL   string `json:"url"`
	Lang  string `json:"lang"`
	Likes string `json:"likes"`
}

// Which fanart.tv sets become which kind of image, best set first.
var fanartKinds = map[string][]string{
	"logo":     {"hdmovielogo", "hdtvlogo", "movielogo", "clearlogo", "hdmusiclogo", "musiclogo"},
	"banner":   {"moviebanner", "tvbanner", "musicbanner"},
	"thumb":    {"moviethumb", "tvthumb"},
	"poster":   {"movieposter", "tvposter", "artistthumb"},
	"backdrop": {"moviebackground", "showbackground", "artistbackground"},
}

// ArtistImages returns a music artist's artwork by MusicBrainz id.
func (f *Fanart) ArtistImages(ctx context.Context, mbid string) ([]ImageMeta, error) {
	return f.images(ctx, "music/"+url.PathEscape(mbid), "")
}

// MovieImages returns a movie's artwork by TMDb id; nothing found is not an error.
func (f *Fanart) MovieImages(ctx context.Context, tmdbID, lang string) ([]ImageMeta, error) {
	return f.images(ctx, "movies/"+url.PathEscape(tmdbID), lang)
}

// ShowImages returns a show's artwork by TheTVDB id.
func (f *Fanart) ShowImages(ctx context.Context, tvdbID, lang string) ([]ImageMeta, error) {
	return f.images(ctx, "tv/"+url.PathEscape(tvdbID), lang)
}

func (f *Fanart) images(ctx context.Context, path, lang string) ([]ImageMeta, error) {
	if f.key == "" {
		return nil, nil
	}
	body, err := f.fetch(ctx, path)
	if err != nil || len(body) == 0 {
		return nil, err
	}
	var sets map[string]json.RawMessage
	if err := json.Unmarshal(body, &sets); err != nil {
		return nil, fmt.Errorf("fanart.tv: %w", err)
	}
	// The viewer's language first, then English, then textless; most liked within.
	rank := func(l string) int {
		switch l {
		case lang:
			return 0
		case "en":
			return 1
		case "":
			return 2
		}
		return 3
	}
	var out []ImageMeta
	for _, kind := range []string{"logo", "banner", "thumb", "poster", "backdrop"} {
		var imgs []ImageMeta
		for _, set := range fanartKinds[kind] {
			var list []fanartImage
			if raw, ok := sets[set]; !ok || json.Unmarshal(raw, &list) != nil {
				continue
			}
			for _, im := range list {
				if !strings.HasPrefix(im.URL, "https://") && !strings.HasPrefix(im.URL, "http://") {
					continue
				}
				l := im.Lang
				if l == "00" { // no text
					l = ""
				}
				likes, _ := strconv.Atoi(im.Likes)
				imgs = append(imgs, ImageMeta{Kind: kind, URL: im.URL, Language: l, Votes: float64(likes),
					Provider: domain.ProviderFanart})
			}
			if len(imgs) > 0 {
				break // the best set that has any
			}
		}
		sort.SliceStable(imgs, func(i, j int) bool {
			if ri, rj := rank(imgs[i].Language), rank(imgs[j].Language); ri != rj {
				return ri < rj
			}
			return imgs[i].Votes > imgs[j].Votes
		})
		if len(imgs) > 10 {
			imgs = imgs[:10]
		}
		out = append(out, imgs...)
	}
	return out, nil
}

func (f *Fanart) fetch(ctx context.Context, path string) ([]byte, error) {
	cacheKey := "fanart:" + path
	if f.cache != nil && !isFresh(ctx) {
		if b, ok, err := f.cache.Get(ctx, cacheKey); err == nil && ok {
			return b, nil // empty: remembered as not found
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.base+"/"+path+"?"+url.Values{"api_key": {f.key}}.Encode(), nil)
	if err != nil {
		return nil, errors.New("fanart.tv: bad request")
	}
	req.Header.Set("User-Agent", "Muncher media server")
	resp, err := f.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the URL holds the key
		}
		return nil, fmt.Errorf("fanart.tv: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		if f.cache != nil {
			_ = f.cache.Put(ctx, cacheKey, []byte{}, fanartTTL)
		}
		return nil, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, ErrFanartAuth
	default:
		return nil, fmt.Errorf("fanart.tv: HTTP %d", resp.StatusCode)
	}
	if f.cache != nil {
		_ = f.cache.Put(ctx, cacheKey, body, fanartTTL)
	}
	return body, nil
}

// Check verifies the key with a well-known movie.
func (f *Fanart) Check(ctx context.Context) error {
	_, err := f.fetch(Fresh(ctx), "movies/348")
	return err
}
