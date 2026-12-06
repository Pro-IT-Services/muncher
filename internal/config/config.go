// Package config handles the bootstrap configuration: the few settings needed
// before the database is reachable (listen address, database connection,
// paths). Everything else lives in the database's settings table.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"muncher/internal/forwarded"
)

// FileName is the bootstrap file inside the data directory.
const FileName = "config.yaml"

// DefaultListen is the default HTTP listen address.
const DefaultListen = ":8585"

// Bootstrap is the content of config.yaml.
type Bootstrap struct {
	Listen       string   `yaml:"listen"`
	Database     Database `yaml:"database"`
	CacheDir     string   `yaml:"cache_dir,omitempty"`
	TranscodeDir string   `yaml:"transcode_dir,omitempty"`
	// TrustedProxies are the reverse proxies whose X-Forwarded-For,
	// X-Forwarded-Proto and X-Forwarded-Host are believed: addresses,
	// networks ("172.16.0.0/12"), "loopback" or "private".
	// MUNCHER_TRUSTED_PROXIES (comma separated) overrides the list.
	TrustedProxies []string `yaml:"trusted_proxies,omitempty"`
	// AppOrigins are web origins besides file:// (a packaged TV app) whose
	// pages may use the API with a sign-in token, exactly as the browser sends
	// them ("https://tv.example.com"). MUNCHER_APP_ORIGINS (comma separated)
	// overrides the list.
	AppOrigins []string `yaml:"app_origins,omitempty"`
}

// Database selects and configures the database backend.
type Database struct {
	Driver   string    `yaml:"driver"` // "sqlite" or "postgres"
	SQLite   *SQLite   `yaml:"sqlite,omitempty"`
	Postgres *Postgres `yaml:"postgres,omitempty"`
}

// SQLite settings. An empty Path means <data dir>/muncher.db.
type SQLite struct {
	Path string `yaml:"path,omitempty" json:"path,omitempty"`
}

// Postgres connection settings.
type Postgres struct {
	Host     string `yaml:"host" json:"host"`
	Port     int    `yaml:"port,omitempty" json:"port,omitempty"`
	Database string `yaml:"database" json:"database"`
	User     string `yaml:"user" json:"user"`
	Password string `yaml:"password,omitempty" json:"password,omitempty"`
	SSLMode  string `yaml:"sslmode,omitempty" json:"sslmode,omitempty"`
}

var validSSLModes = map[string]bool{
	"": true, "disable": true, "allow": true, "prefer": true,
	"require": true, "verify-ca": true, "verify-full": true,
}

// Validate checks the database settings without connecting.
func (d *Database) Validate() error {
	switch d.Driver {
	case "sqlite":
		if d.SQLite != nil && d.SQLite.Path != "" && !filepath.IsAbs(d.SQLite.Path) {
			return errors.New("sqlite path must be absolute")
		}
	case "postgres":
		p := d.Postgres
		if p == nil || p.Host == "" || p.Database == "" || p.User == "" {
			return errors.New("postgres needs host, database and user")
		}
		if p.Port < 0 || p.Port > 65535 {
			return errors.New("postgres port out of range")
		}
		if !validSSLModes[p.SSLMode] {
			return fmt.Errorf("unknown sslmode %q", p.SSLMode)
		}
	default:
		return fmt.Errorf("unknown database driver %q (use sqlite or postgres)", d.Driver)
	}
	return nil
}

// SQLitePath returns the database file path, defaulting into dataDir.
func (d *Database) SQLitePath(dataDir string) string {
	if d.SQLite != nil && d.SQLite.Path != "" {
		return d.SQLite.Path
	}
	return filepath.Join(dataDir, "muncher.db")
}

// PostgresDSN builds a pgx connection URL. Host may be a Unix socket directory.
func (d *Database) PostgresDSN() string {
	p := d.Postgres
	q := url.Values{}
	if p.SSLMode != "" {
		q.Set("sslmode", p.SSLMode)
	}
	u := url.URL{Scheme: "postgres", Path: "/" + p.Database}
	if p.Password != "" {
		u.User = url.UserPassword(p.User, p.Password)
	} else {
		u.User = url.User(p.User)
	}
	if strings.HasPrefix(p.Host, "/") {
		q.Set("host", p.Host) // Unix socket directory
		if p.Port != 0 {
			q.Set("port", strconv.Itoa(p.Port))
		}
	} else {
		u.Host = p.Host
		if p.Port != 0 {
			u.Host = p.Host + ":" + strconv.Itoa(p.Port)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// Paths are the resolved directories the server uses.
type Paths struct {
	DataDir      string
	ConfigFile   string
	CacheDir     string
	TranscodeDir string
}

// DefaultDataDir returns the per-OS data directory.
func DefaultDataDir() string {
	switch runtime.GOOS {
	case "windows":
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "Muncher")
		}
	case "darwin":
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, "Library", "Application Support", "Muncher")
		}
	}
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		return filepath.Join(x, "muncher")
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, ".local", "share", "muncher")
	}
	return "muncher-data"
}

// ResolveDataDir applies flag, then MUNCHER_DATA_DIR, then the OS default.
func ResolveDataDir(flag string) (string, error) {
	d := flag
	if d == "" {
		d = os.Getenv("MUNCHER_DATA_DIR")
	}
	if d == "" {
		d = DefaultDataDir()
	}
	return filepath.Abs(d)
}

// Load reads config.yaml from dataDir and applies environment overrides.
// found is false when neither the file nor MUNCHER_DB_DRIVER exists, which
// means the server must run the setup wizard.
func Load(dataDir string) (b *Bootstrap, paths Paths, found bool, err error) {
	b = &Bootstrap{Listen: DefaultListen}
	file := filepath.Join(dataDir, FileName)
	raw, err := os.ReadFile(file)
	switch {
	case err == nil:
		if err := yaml.Unmarshal(raw, b); err != nil {
			return nil, Paths{}, false, fmt.Errorf("config: parse %s: %w", file, err)
		}
		found = true
	case errors.Is(err, fs.ErrNotExist):
	default:
		return nil, Paths{}, false, fmt.Errorf("config: read %s: %w", file, err)
	}
	if applyEnv(b) {
		found = true
	}
	if b.Listen == "" {
		b.Listen = DefaultListen
	}
	if _, err := forwarded.Parse(b.TrustedProxies); err != nil {
		return nil, Paths{}, false, fmt.Errorf("config: %w", err)
	}
	if found {
		if err := b.Database.Validate(); err != nil {
			return nil, Paths{}, false, fmt.Errorf("config: %w", err)
		}
	}
	return b, b.resolvePaths(dataDir), found, nil
}

func (b *Bootstrap) resolvePaths(dataDir string) Paths {
	p := Paths{
		DataDir:      dataDir,
		ConfigFile:   filepath.Join(dataDir, FileName),
		CacheDir:     b.CacheDir,
		TranscodeDir: b.TranscodeDir,
	}
	if p.CacheDir == "" {
		p.CacheDir = filepath.Join(dataDir, "cache")
	}
	if p.TranscodeDir == "" {
		p.TranscodeDir = filepath.Join(p.CacheDir, "transcode")
	}
	return p
}

// applyEnv applies MUNCHER_* overrides and reports whether a database
// driver came from the environment (a headless install).
func applyEnv(b *Bootstrap) bool {
	if v := os.Getenv("MUNCHER_LISTEN"); v != "" {
		b.Listen = v
	}
	if v := os.Getenv("MUNCHER_CACHE_DIR"); v != "" {
		b.CacheDir = v
	}
	if v := os.Getenv("MUNCHER_TRANSCODE_DIR"); v != "" {
		b.TranscodeDir = v
	}
	if v, ok := os.LookupEnv("MUNCHER_TRUSTED_PROXIES"); ok {
		b.TrustedProxies = nil
		if strings.TrimSpace(v) != "" {
			b.TrustedProxies = []string{v}
		}
	}
	if v, ok := os.LookupEnv("MUNCHER_APP_ORIGINS"); ok {
		b.AppOrigins = nil
		if strings.TrimSpace(v) != "" {
			b.AppOrigins = []string{v}
		}
	}
	driver := os.Getenv("MUNCHER_DB_DRIVER")
	if driver == "" {
		return false
	}
	b.Database.Driver = driver
	switch driver {
	case "sqlite":
		b.Database.SQLite = &SQLite{Path: os.Getenv("MUNCHER_DB_SQLITE_PATH")}
	case "postgres":
		port, _ := strconv.Atoi(os.Getenv("MUNCHER_DB_PG_PORT"))
		b.Database.Postgres = &Postgres{
			Host:     os.Getenv("MUNCHER_DB_PG_HOST"),
			Port:     port,
			Database: os.Getenv("MUNCHER_DB_PG_DATABASE"),
			User:     os.Getenv("MUNCHER_DB_PG_USER"),
			Password: os.Getenv("MUNCHER_DB_PG_PASSWORD"),
			SSLMode:  os.Getenv("MUNCHER_DB_PG_SSLMODE"),
		}
	}
	return true
}

// Save writes config.yaml atomically with owner-only permissions, because it
// may contain the database password.
func Save(dataDir string, b *Bootstrap) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	raw, err := yaml.Marshal(b)
	if err != nil {
		return err
	}
	header := []byte("# Muncher bootstrap configuration. Written by the setup wizard.\n" +
		"# Everything else is configured in the web interface.\n")
	tmp, err := os.CreateTemp(dataDir, ".config-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(header, raw...)); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dataDir, FileName))
}
