package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"

	"muncher/internal/db"
	"muncher/internal/secrets"
)

// Settings keys.
const (
	keyLanguage = "metadata.language"
	keyCountry  = "metadata.country"
	keyTMDb     = "metadata.tmdb_key" // encrypted
)

// Settings are the admin's metadata preferences.
type Settings struct {
	Language string // BCP 47, e.g. "en-US", "sk-SK"
	Country  string // ISO 3166-1, e.g. "US", "SK" (content ratings)
	TMDbKey  string // v3 API key or v4 read access token
	// TMDbFromEnv is true when the key comes from MUNCHER_TMDB_KEY.
	TMDbFromEnv bool
}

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
	if strings.ContainsAny(s.TMDbKey, " \t\r\n") {
		return errors.New("the TMDb key must not contain spaces")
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

// LoadSettings reads the settings. MUNCHER_TMDB_KEY overrides a stored key.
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
	if env := os.Getenv("MUNCHER_TMDB_KEY"); env != "" {
		s.TMDbKey, s.TMDbFromEnv = env, true
		return s, nil
	}
	enc, err := getString(ctx, store, keyTMDb)
	if err != nil {
		return s, err
	}
	if key, err := box.Decrypt(enc); err == nil {
		s.TMDbKey = key
	}
	return s, nil
}

// SaveSettings stores the settings; keepKey leaves the stored key untouched.
func SaveSettings(ctx context.Context, store db.Store, box *secrets.Box, s Settings, keepKey bool) error {
	if err := s.Validate(); err != nil {
		return err
	}
	enc, err := box.Encrypt(s.TMDbKey)
	if err != nil {
		return err
	}
	return store.InTx(ctx, func(r db.Repos) error {
		if err := setString(ctx, r, keyLanguage, s.Language); err != nil {
			return err
		}
		if err := setString(ctx, r, keyCountry, s.Country); err != nil {
			return err
		}
		if keepKey {
			return nil
		}
		return setString(ctx, r, keyTMDb, enc)
	})
}
