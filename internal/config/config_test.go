package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLoadMissingMeansSetup(t *testing.T) {
	t.Setenv("MUNCHER_DB_DRIVER", "")
	dir := t.TempDir()
	b, p, found, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatal("found should be false without a config file")
	}
	if b.Listen != DefaultListen || p.CacheDir != filepath.Join(dir, "cache") {
		t.Fatalf("defaults wrong: %+v %+v", b, p)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	t.Setenv("MUNCHER_DB_DRIVER", "")
	dir := t.TempDir()
	in := &Bootstrap{
		Listen: "127.0.0.1:9000",
		Database: Database{Driver: "postgres", Postgres: &Postgres{
			Host: "db.local", Port: 5433, Database: "muncher", User: "m", Password: "p@ss word", SSLMode: "require",
		}},
	}
	if err := Save(dir, in); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(filepath.Join(dir, FileName))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("config mode %v, want 0600", st.Mode().Perm())
		}
	}
	out, _, found, err := Load(dir)
	if err != nil || !found {
		t.Fatalf("load: found=%v err=%v", found, err)
	}
	if out.Listen != in.Listen || *out.Database.Postgres != *in.Database.Postgres {
		t.Fatalf("round trip mismatch: %+v", out.Database.Postgres)
	}
}

func TestEnvMakesHeadlessConfig(t *testing.T) {
	t.Setenv("MUNCHER_DB_DRIVER", "sqlite")
	t.Setenv("MUNCHER_DB_SQLITE_PATH", "")
	_, _, found, err := Load(t.TempDir())
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
}

func TestPostgresDSN(t *testing.T) {
	cases := []struct {
		p    Postgres
		want string
	}{
		{Postgres{Host: "db", Port: 5432, Database: "m", User: "u", Password: "a/b c", SSLMode: "require"},
			"postgres://u:a%2Fb%20c@db:5432/m?sslmode=require"},
		{Postgres{Host: "/var/run/postgresql", Database: "m", User: "u"},
			"postgres://u@/m?host=%2Fvar%2Frun%2Fpostgresql"},
	}
	for _, c := range cases {
		d := Database{Driver: "postgres", Postgres: &c.p}
		if got := d.PostgresDSN(); got != c.want {
			t.Errorf("DSN = %s, want %s", got, c.want)
		}
	}
}

func TestValidate(t *testing.T) {
	bad := []Database{
		{Driver: "mysql"},
		{Driver: "sqlite", SQLite: &SQLite{Path: "relative.db"}},
		{Driver: "postgres", Postgres: &Postgres{Host: "h"}},
		{Driver: "postgres", Postgres: &Postgres{Host: "h", Database: "d", User: "u", SSLMode: "maybe"}},
	}
	for _, d := range bad {
		if d.Validate() == nil {
			t.Errorf("expected error for %+v", d)
		}
	}
}

func TestTrustedProxies(t *testing.T) {
	t.Setenv("MUNCHER_DB_DRIVER", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("listen: \":8585\"\ndatabase:\n  driver: sqlite\ntrusted_proxies: [\"172.18.0.0/16\", loopback]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, _, _, err := Load(dir)
	if err != nil || len(b.TrustedProxies) != 2 {
		t.Fatalf("from the file: %+v %v", b, err)
	}
	// The environment wins, and an empty value trusts nobody.
	t.Setenv("MUNCHER_TRUSTED_PROXIES", "10.0.0.2, 10.0.1.0/24")
	if b, _, _, err = Load(dir); err != nil || len(b.TrustedProxies) != 1 || b.TrustedProxies[0] != "10.0.0.2, 10.0.1.0/24" {
		t.Fatalf("from the environment: %+v %v", b, err)
	}
	t.Setenv("MUNCHER_TRUSTED_PROXIES", "")
	if b, _, _, err = Load(dir); err != nil || len(b.TrustedProxies) != 0 {
		t.Fatalf("emptied: %+v %v", b, err)
	}
	// A mistake stops the server instead of trusting the wrong addresses.
	t.Setenv("MUNCHER_TRUSTED_PROXIES", "proxy.lan")
	if _, _, _, err = Load(dir); err == nil {
		t.Fatal("a host name was accepted")
	}
}
