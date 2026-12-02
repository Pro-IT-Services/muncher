package metadata

import (
	"path/filepath"
	"testing"

	"muncher/internal/buildinfo"
	"muncher/internal/db/sqlite"
	"muncher/internal/secrets"
)

// Which key is used: the server's environment, then the admin's own, then
// Muncher's built-in one (unless the admin turned built-in keys off). A
// built-in key is never stored.
func TestBuiltInKeys(t *testing.T) {
	t.Setenv("MUNCHER_TMDB_KEY", "")
	t.Setenv("MUNCHER_FANART_KEY", "")
	oldT, oldF := buildinfo.TMDbKey, buildinfo.FanartKey
	buildinfo.TMDbKey, buildinfo.FanartKey = "built-in-tmdb", "built-in-fanart"
	t.Cleanup(func() { buildinfo.TMDbKey, buildinfo.FanartKey = oldT, oldF })

	store, err := sqlite.Open(bg, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Migrate(bg); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	load := func() Settings {
		t.Helper()
		s, err := LoadSettings(bg, store, box)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	// A new server uses the built-in keys.
	s := load()
	if !s.UseBuiltIn || s.TMDbKey != "built-in-tmdb" || !s.TMDbBuiltIn || s.FanartKey != "built-in-fanart" || !s.FanartBuiltIn {
		t.Fatalf("new server: %+v", s)
	}
	// Saving other settings does not store the built-in keys as the admin's.
	s.Language = "sk-SK"
	if err := SaveSettings(bg, store, box, s, Keep{}); err != nil {
		t.Fatal(err)
	}
	buildinfo.TMDbKey = ""
	if s := load(); s.TMDbKey != "" || s.Language != "sk-SK" {
		t.Fatalf("a built-in key was stored: %+v", s)
	}
	buildinfo.TMDbKey = "built-in-tmdb"

	// The admin's own key wins over the built-in one.
	s = load()
	s.TMDbKey, s.TMDbBuiltIn = "own-tmdb", false
	if err := SaveSettings(bg, store, box, s, Keep{Fanart: true}); err != nil {
		t.Fatal(err)
	}
	if s := load(); s.TMDbKey != "own-tmdb" || s.TMDbBuiltIn || s.FanartKey != "built-in-fanart" {
		t.Fatalf("own key: %+v", s)
	}

	// The server's environment wins over both.
	t.Setenv("MUNCHER_TMDB_KEY", "env-tmdb")
	if s := load(); s.TMDbKey != "env-tmdb" || !s.TMDbFromEnv || s.TMDbBuiltIn {
		t.Fatalf("env key: %+v", s)
	}
	t.Setenv("MUNCHER_TMDB_KEY", "")

	// Own keys only: the built-in ones are not used.
	s = load()
	s.UseBuiltIn = false
	if err := SaveSettings(bg, store, box, s, Keep{TMDb: true, OMDb: true, Fanart: true}); err != nil {
		t.Fatal(err)
	}
	if s := load(); s.UseBuiltIn || s.TMDbKey != "own-tmdb" || s.FanartKey != "" || s.FanartBuiltIn {
		t.Fatalf("own keys only: %+v", s)
	}
}
