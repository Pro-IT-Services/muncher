package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"

	"muncher/internal/buildinfo"
	"muncher/internal/db"
	"muncher/internal/secrets"
)

// Settings keys.
const (
	keyLanguage = "metadata.language"
	keyCountry  = "metadata.country"
	keyTMDb     = "metadata.tmdb_key"   // encrypted
	keyOMDb     = "metadata.omdb_key"   // encrypted
	keyFanart   = "metadata.fanart_key" // encrypted
	keyMBOff    = "metadata.musicbrainz_off"
	keyOwnOnly  = "metadata.builtin_keys_off" // "1": the admin chose to use only their own keys
)

// Settings are the admin's metadata preferences.
type Settings struct {
	Language string // BCP 47, e.g. "en-US", "sk-SK"
	Country  string // ISO 3166-1, e.g. "US", "SK" (content ratings)
	TMDbKey  string // v3 API key or v4 read access token
	// TMDbFromEnv is true when the key comes from MUNCHER_TMDB_KEY.
	TMDbFromEnv bool
	// OMDbKey adds IMDb, Rotten Tomatoes and Metacritic scores.
	OMDbKey     string
	OMDbFromEnv bool
	// FanartKey adds logos, banners and landscape art from fanart.tv.
	FanartKey     string
	FanartFromEnv bool
	// MusicBrainzOff stops music lookups on musicbrainz.org and the Cover
	// Art Archive; music then uses file tags and local art only.
	MusicBrainzOff bool
	// UseBuiltIn lets Muncher's own keys (see buildinfo) stand in for a
	// provider the admin has no key for. On unless the admin turned it off.
	UseBuiltIn bool
	// TMDbBuiltIn and FanartBuiltIn are true when the key in use is
	// Muncher's own. Such a key is never stored.
	TMDbBuiltIn   bool
	FanartBuiltIn bool
}

// BuiltIn reports which providers this build has its own keys for.
func BuiltIn() (tmdb, fanart bool) { return buildinfo.TMDbKey != "", buildinfo.FanartKey != "" }

// Keep lists the stored keys a save leaves untouched.
type Keep struct{ TMDb, OMDb, Fanart bool }

var (
	languageRE = regexp.MustCompile(`^[a-z]{2}(-[A-Z]{2})?$`)
	countryRE  = regexp.MustCompile(`^[A-Z]{2}$`)
)

// Validate checks language and country codes.
func (s Settings) Validate() error {
	if !languageRE.MatchString(s.Language) {
		return errors.New(`language must look like "en" or "en-US"`)
	}
	if !countryRE.MatchString(s.Country) {
		return errors.New(`country must be a two-letter code such as "US"`)
	}
	for _, k := range []struct{ name, key string }{{"TMDb", s.TMDbKey}, {"OMDb", s.OMDbKey}, {"fanart.tv", s.FanartKey}} {
		if strings.ContainsAny(k.key, " \t\r\n") {
			return errors.New("the " + k.name + " key must not contain spaces")
		}
	}
	return nil
}

// LanguageCode returns the two-letter language ("sk" for "sk-SK").
func (s Settings) LanguageCode() string {
	l, _, _ := strings.Cut(s.Language, "-")
	return l
}

func getString(ctx context.Context, store db.Store, key string) (string, error) {
	raw, err := store.Settings().Get(ctx, key)
	if errors.Is(err, db.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var v string
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return "", err
	}
	return v, nil
}

func setString(ctx context.Context, r db.Repos, key, v string) error {
	b, _ := json.Marshal(v)
	return r.Settings().Set(ctx, key, string(b))
}

// LoadSettings reads the settings. For each provider the key is the first of:
// MUNCHER_TMDB_KEY, MUNCHER_OMDB_KEY or MUNCHER_FANART_KEY on the server; the
// admin's own stored key; Muncher's built-in key, unless the admin turned
// built-in keys off.
// A key that cannot be decrypted (database moved to another server) is
// treated as missing.
func LoadSettings(ctx context.Context, store db.Store, box *secrets.Box) (Settings, error) {
	s := Settings{Language: "en-US", Country: "US"}
	if v, err := getString(ctx, store, keyLanguage); err != nil {
		return s, err
	} else if v != "" {
		s.Language = v
	}
	if v, err := getString(ctx, store, keyCountry); err != nil {
		return s, err
	} else if v != "" {
		s.Country = v
	}
	if v, err := getString(ctx, store, keyMBOff); err != nil {
		return s, err
	} else {
		s.MusicBrainzOff = v == "1"
	}
	var err error
	if s.TMDbKey, s.TMDbFromEnv, err = loadKey(ctx, store, box, keyTMDb, "MUNCHER_TMDB_KEY"); err != nil {
		return s, err
	}
	if s.OMDbKey, s.OMDbFromEnv, err = loadKey(ctx, store, box, keyOMDb, "MUNCHER_OMDB_KEY"); err != nil {
		return s, err
	}
	if s.FanartKey, s.FanartFromEnv, err = loadKey(ctx, store, box, keyFanart, "MUNCHER_FANART_KEY"); err != nil {
		return s, err
	}
	ownOnly, err := getString(ctx, store, keyOwnOnly)
	if err != nil {
		return s, err
	}
	s.UseBuiltIn = ownOnly != "1"
	if s.UseBuiltIn {
		if s.TMDbKey == "" && buildinfo.TMDbKey != "" {
			s.TMDbKey, s.TMDbBuiltIn = buildinfo.TMDbKey, true
		}
		if s.FanartKey == "" && buildinfo.FanartKey != "" {
			s.FanartKey, s.FanartBuiltIn = buildinfo.FanartKey, true
		}
	}
	return s, nil
}

// loadKey reads one encrypted key; the environment variable wins.
func loadKey(ctx context.Context, store db.Store, box *secrets.Box, key, env string) (string, bool, error) {
	if v := os.Getenv(env); v != "" {
		return v, true, nil
	}
	enc, err := getString(ctx, store, key)
	if err != nil {
		return "", false, err
	}
	if v, err := box.Decrypt(enc); err == nil {
		return v, false, nil
	}
	return "", false, nil
}

// SaveSettings stores the settings; keys marked in keep are left as stored.
func SaveSettings(ctx context.Context, store db.Store, box *secrets.Box, s Settings, keep Keep) error {
	if err := s.Validate(); err != nil {
		return err
	}
	type entry struct {
		key, value string
		keep       bool
	}
	// A built-in key is never stored as if it were the admin's.
	keys := []entry{{keyTMDb, s.TMDbKey, keep.TMDb || s.TMDbBuiltIn}, {keyOMDb, s.OMDbKey, keep.OMDb},
		{keyFanart, s.FanartKey, keep.Fanart || s.FanartBuiltIn}}
	enc := make([]string, len(keys))
	for i, k := range keys {
		var err error
		if enc[i], err = box.Encrypt(k.value); err != nil {
			return err
		}
	}
	return store.InTx(ctx, func(r db.Repos) error {
		if err := setString(ctx, r, keyLanguage, s.Language); err != nil {
			return err
		}
		if err := setString(ctx, r, keyCountry, s.Country); err != nil {
			return err
		}
		off := ""
		if s.MusicBrainzOff {
			off = "1"
		}
		if err := setString(ctx, r, keyMBOff, off); err != nil {
			return err
		}
		ownOnly := ""
		if !s.UseBuiltIn {
			ownOnly = "1"
		}
		if err := setString(ctx, r, keyOwnOnly, ownOnly); err != nil {
			return err
		}
		for i, k := range keys {
			if k.keep {
				continue
			}
			if err := setString(ctx, r, k.key, enc[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

// standInVars are the environment variables that point a provider at
// another address (a local stand-in, for development and tests).
var standInVars = []struct{ env, name string }{
	{"MUNCHER_TMDB_URL", "TMDb"}, {"MUNCHER_FANART_URL", "fanart.tv"}, {"MUNCHER_OMDB_URL", "OMDb"},
	{"MUNCHER_MUSICBRAINZ_URL", "MusicBrainz"}, {"MUNCHER_COVERART_URL", "Cover Art Archive"},
	{"MUNCHER_ANILIST_URL", "AniList"},
}

// StandIns lists the providers this server reaches at another address than
// the real service, as "TMDb (MUNCHER_TMDB_URL)". Keys are then not checked
// by the real service, and real titles do not match.
func StandIns() []string {
	var out []string
	for _, v := range standInVars {
		if os.Getenv(v.env) != "" {
			out = append(out, v.name+" ("+v.env+")")
		}
	}
	return out
}
