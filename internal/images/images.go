// Package images serves artwork. Remote images (TMDb) are downloaded into
// the cache on first use; local images are read from the library folders.
//
// Downloads only go to allowed hosts (no server-side request forgery through
// stored URLs), must be real images, and are size-limited. Local files must
// resolve, symlinks included, to a path inside the owning library.
package images

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"muncher/internal/fsroot"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"

	"muncher/internal/books"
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
	// FFmpeg takes pictures out of audio files (album covers inside the
	// tags); empty leaves them out.
	FFmpeg string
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
	if fileID, ok := strings.CutPrefix(img.URL, "bookcover:"); ok {
		v, err, _ := c.group.Do(img.URL, func() (any, error) { return c.bookCover(ctx, img, fileID) })
		if err != nil {
			return "", err
		}
		return v.(string), nil
	}
	if fileID, ok := strings.CutPrefix(img.URL, "embedded:"); ok {
		v, err, _ := c.group.Do(img.URL, func() (any, error) { return c.embedded(ctx, img, fileID) })
		if err != nil {
			return "", err
		}
		return v.(string), nil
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
		// ".archive.org" allows every subdomain, over HTTPS only.
		if strings.HasPrefix(h, ".") && len(h) > 1 && strings.HasSuffix(strings.ToLower(u.Hostname()), strings.ToLower(h)) && u.Port() == "" {
			return u.Scheme == "https"
		}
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

// embedded takes the picture out of a media file with FFmpeg and keeps it
// in the cache, named after the file's content so a retagged file gets a
// fresh copy.
func (c *Cache) embedded(ctx context.Context, img *domain.Image, fileID string) (string, error) {
	if c.FFmpeg == "" {
		return "", ErrNotAllowed
	}
	f, err := c.Store.Media().GetFile(ctx, fileID)
	if err != nil {
		return "", err
	}
	if f.MissingSince != nil {
		return "", db.ErrNotFound
	}
	sum := sha256.Sum256([]byte(f.ID + ":" + f.ContentHash))
	name := hex.EncodeToString(sum[:])
	dir := filepath.Join(c.Dir, "embedded", name[:2])
	final := filepath.Join(dir, name)
	if st, err := os.Stat(final); err == nil && st.Mode().IsRegular() {
		_ = c.Store.Metadata().SetImagePath(ctx, img.ID, final)
		return final, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp := filepath.Join(dir, ".x-"+name)
	defer os.Remove(tmp)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// The path is an argument of its own, never through a shell; "file:"
	// keeps a name starting with "-" or holding ":" from being read as an
	// option or protocol.
	// The file is opened inside its library folder and handed over as a
	// descriptor, so a symlink in the library cannot point FFmpeg elsewhere.
	pin, err := c.pinFile(ctx, f)
	if err != nil {
		return "", err
	}
	defer pin.Close()
	cmd := exec.CommandContext(ctx, c.FFmpeg, "-v", "error", "-nostdin", "-y", "-i", "file:"+pin.Path,
		"-map", "0:v:0", "-frames:v", "1", "-c:v", "copy", "-f", "image2", tmp)
	cmd.ExtraFiles = pin.Extra()
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("embedded picture: %v: %s", err, strings.TrimSpace(string(out)))
	}
	st, err := os.Stat(tmp)
	if err != nil || st.Size() == 0 || st.Size() > MaxBytes {
		return "", errors.New("embedded picture: none or too large")
	}
	head := make([]byte, 512)
	fh, err := os.Open(tmp)
	if err != nil {
		return "", err
	}
	n, _ := io.ReadFull(fh, head)
	fh.Close()
	if !strings.HasPrefix(http.DetectContentType(head[:n]), "image/") {
		return "", errors.New("embedded picture is not an image")
	}
	if err := os.Rename(tmp, final); err != nil {
		return "", err
	}
	if err := c.Store.Metadata().SetImagePath(ctx, img.ID, final); err != nil {
		return "", err
	}
	return final, nil
}

// bookCover takes an EPUB's cover or a comic's first page out of the
// archive and keeps it in the cache.
func (c *Cache) bookCover(ctx context.Context, img *domain.Image, fileID string) (string, error) {
	f, err := c.Store.Media().GetFile(ctx, fileID)
	if err != nil {
		return "", err
	}
	if f.MissingSince != nil {
		return "", db.ErrNotFound
	}
	sum := sha256.Sum256([]byte("book:" + f.ID + ":" + f.ContentHash))
	name := hex.EncodeToString(sum[:])
	dir := filepath.Join(c.Dir, "embedded", name[:2])
	final := filepath.Join(dir, name)
	if st, err := os.Stat(final); err == nil && st.Mode().IsRegular() {
		_ = c.Store.Metadata().SetImagePath(ctx, img.ID, final)
		return final, nil
	}
	bf, err := c.openFile(ctx, f)
	if err != nil {
		return "", err
	}
	defer bf.Close()
	bst, err := bf.Stat()
	if err != nil {
		return "", err
	}
	zr, err := zip.NewReader(bf, bst.Size())
	if err != nil {
		return "", err
	}
	entry := ""
	switch books.Format(f.Path) {
	case "epub":
		if e, err := books.OpenEPUB(zr); err == nil {
			entry = e.Cover
		}
	case "cbz":
		if cm, err := books.OpenComic(zr); err == nil {
			entry = cm.Pages[0]
		}
	}
	zf := books.Find(zr, entry)
	if entry == "" || zf == nil {
		return "", db.ErrNotFound
	}
	data, err := books.ReadEntry(zf, MaxBytes)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(http.DetectContentType(data), "image/") {
		return "", errors.New("book cover is not an image")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".b-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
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

// openFile opens a catalogued file inside its library's folders (through
// os.Root), refusing one that a symlink leads outside them.
func (c *Cache) openFile(ctx context.Context, f *domain.MediaFile) (*os.File, error) {
	lib, err := c.Store.Libraries().Get(ctx, f.LibraryID)
	if err != nil {
		return nil, err
	}
	fh, _, err := fsroot.OpenIn(lib.Paths, f.Path)
	if err != nil {
		return nil, ErrNotAllowed
	}
	return fh, nil
}

// pinFile is openFile for FFmpeg: the checked file as an inherited descriptor.
func (c *Cache) pinFile(ctx context.Context, f *domain.MediaFile) (*fsroot.Pinned, error) {
	lib, err := c.Store.Libraries().Get(ctx, f.LibraryID)
	if err != nil {
		return nil, err
	}
	p, err := fsroot.Pin(lib.Paths, f.Path)
	if err != nil {
		return nil, ErrNotAllowed
	}
	return p, nil
}
