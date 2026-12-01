// Package images serves artwork. Remote images (TMDb) are downloaded into
// the cache on first use; local images are read from the library folders.
//
// Downloads only go to allowed hosts (no server-side request forgery through
// stored URLs), must be real images, and are size-limited. Local files must
// resolve, symlinks included, to a path inside the owning library.
package images

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// MaxBytes is the largest image accepted from a provider.
const MaxBytes = 15 << 20

// ErrNotAllowed is returned for images outside the allowed hosts or folders.
var ErrNotAllowed = errors.New("image source not allowed")

// Cache resolves images to files on disk.
type Cache struct {
	Store db.Store
	Dir   string
	// Hosts returns the hosts remote images may be downloaded from.
	Hosts  func() []string
	Client *http.Client
	group  singleflight.Group
}

// File returns the path of the image file, downloading it if needed.
func (c *Cache) File(ctx context.Context, img *domain.Image) (string, error) {
	if img.Source == "local" {
		return c.localFile(ctx, img)
	}
	if img.Path != "" && strings.HasPrefix(img.Path, c.Dir+string(filepath.Separator)) {
		if st, err := os.Stat(img.Path); err == nil && st.Mode().IsRegular() {
			return img.Path, nil
		}
	}
	v, err, _ := c.group.Do(img.URL, func() (any, error) { return c.download(ctx, img) })
	if err != nil {
		return "", err
	}
	return v.(string), nil
}

func (c *Cache) allowed(u *url.URL) bool {
	if u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	for _, h := range c.Hosts() {
		if h != "" && strings.EqualFold(u.Host, h) {
			// Plain HTTP only for a local stand-in server.
			return u.Scheme == "https" || strings.HasPrefix(u.Hostname(), "127.") || u.Hostname() == "localhost"
		}
	}
	return false
}

func (c *Cache) download(ctx context.Context, img *domain.Image) (string, error) {
	u, err := url.Parse(img.URL)
	if err != nil || !c.allowed(u) {
		return "", ErrNotAllowed
	}
	sum := sha256.Sum256([]byte(img.URL))
	name := hex.EncodeToString(sum[:])
	dir := filepath.Join(c.Dir, name[:2])
	final := filepath.Join(dir, name)
	if st, err := os.Stat(final); err == nil && st.Mode().IsRegular() {
		_ = c.Store.Metadata().SetImagePath(ctx, img.ID, final)
		return final, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, img.URL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Muncher media server")
	client := c.Client
	if client == nil {
		client = &http.Client{
			Timeout: 30 * time.Second,
			// Redirects must stay on allowed hosts too.
			CheckRedirect: func(r *http.Request, via []*http.Request) error {
				if len(via) > 3 || !c.allowed(r.URL) {
					return ErrNotAllowed
				}
				return nil
			},
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("image download: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > MaxBytes {
		return "", errors.New("image too large")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".dl-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	head := make([]byte, 512)
	n, _ := io.ReadFull(resp.Body, head)
	if !strings.HasPrefix(http.DetectContentType(head[:n]), "image/") {
		tmp.Close()
		return "", errors.New("download is not an image")
	}
	if _, err := tmp.Write(head[:n]); err != nil {
		tmp.Close()
		return "", err
	}
	written, err := io.Copy(tmp, io.LimitReader(resp.Body, MaxBytes-int64(n)+1))
	if err != nil {
		tmp.Close()
		return "", err
	}
	if int64(n)+written > MaxBytes {
		tmp.Close()
		return "", errors.New("image too large")
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), final); err != nil {
		return "", err
	}
	if err := c.Store.Metadata().SetImagePath(ctx, img.ID, final); err != nil {
		return "", err
	}
	return final, nil
}

// localFile checks that a local image lies inside its item's library.
func (c *Cache) localFile(ctx context.Context, img *domain.Image) (string, error) {
	if img.ItemID == "" {
		return "", ErrNotAllowed
	}
	it, err := c.Store.Items().Get(ctx, img.ItemID)
	if err != nil {
		return "", err
	}
	lib, err := c.Store.Libraries().Get(ctx, it.LibraryID)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(img.Path)
	if err != nil {
		return "", db.ErrNotFound
	}
	for _, root := range lib.Paths {
		rr, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		if strings.HasPrefix(real, strings.TrimSuffix(rr, string(filepath.Separator))+string(filepath.Separator)) {
			return real, nil
		}
	}
	return "", ErrNotAllowed
}

// Serve writes an image file to the response.
func Serve(w http.ResponseWriter, r *http.Request, path string) {
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 50<<20 {
		http.NotFound(w, r)
		return
	}
	head := make([]byte, 512)
	n, _ := f.Read(head)
	ct := http.DetectContentType(head[:n])
	if !strings.HasPrefix(ct, "image/") {
		http.NotFound(w, r)
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, "", st.ModTime(), f)
}
