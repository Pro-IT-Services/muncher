package photos

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"
)

// Size is a picture made for browsers.
type Size string

const (
	Thumb Size = "thumb" // fits 480×480: grids
	View  Size = "view"  // fits 2048×2048: the viewer
)

var sizePx = map[Size]int{Thumb: 480, View: 2048}

// ValidSize reports whether s is a size the renderer makes.
func ValidSize(s Size) bool { _, ok := sizePx[s]; return ok }

// Source is the file a picture is made from.
type Source struct {
	FileID      string
	Path        string // checked to be inside its library
	ContentHash string
	Format      string // a photo format, or "video" for a home video
	Orientation int    // EXIF orientation; ignored where a decoder applies it
}

// Renderer makes and caches pictures for browsers.
type Renderer struct {
	FFmpeg   string // required
	DcrawEmu string // LibRaw's dcraw_emu: decodes camera RAW files; optional
	HeifDec  string // libheif's heif-dec: decodes HEIC; optional (FFmpeg reads most)
	CacheDir string
	group    singleflight.Group
	slots    chan struct{}
}

// ErrNoFFmpeg means pictures cannot be made without FFmpeg.
var ErrNoFFmpeg = errors.New("making pictures needs FFmpeg")

// NewRenderer looks for the optional decoders next to FFmpeg's on the path.
func NewRenderer(ffmpeg, cacheDir string) *Renderer {
	r := &Renderer{FFmpeg: ffmpeg, CacheDir: cacheDir, slots: make(chan struct{}, 4)}
	if p, err := exec.LookPath("dcraw_emu"); err == nil {
		r.DcrawEmu = p
	}
	if p, err := exec.LookPath("heif-dec"); err == nil {
		r.HeifDec = p
	}
	return r
}

// orientFilter turns EXIF orientation into FFmpeg filters.
func orientFilter(o int) string {
	switch o {
	case 2:
		return "hflip"
	case 3:
		return "hflip,vflip"
	case 4:
		return "vflip"
	case 5:
		return "transpose=0"
	case 6:
		return "transpose=1"
	case 7:
		return "transpose=3"
	case 8:
		return "transpose=2"
	}
	return ""
}

// Picture returns the path of a cached JPEG of the source in the size,
// making it first if needed.
func (r *Renderer) Picture(ctx context.Context, src Source, size Size) (string, error) {
	if r.FFmpeg == "" {
		return "", ErrNoFFmpeg
	}
	px, ok := sizePx[size]
	if !ok {
		return "", fmt.Errorf("unknown size %q", size)
	}
	sum := sha256.Sum256([]byte(src.FileID + ":" + src.ContentHash + ":" + string(size)))
	name := hex.EncodeToString(sum[:])
	final := filepath.Join(r.CacheDir, name[:2], name+".jpg")
	if st, err := os.Stat(final); err == nil && st.Size() > 0 {
		return final, nil
	}
	v, err, _ := r.group.Do(final, func() (any, error) {
		select {
		case r.slots <- struct{}{}:
			defer func() { <-r.slots }()
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return final, r.make(ctx, src, px, final)
	})
	if err != nil {
		return "", err
	}
	return v.(string), nil
}

func (r *Renderer) make(ctx context.Context, src Source, px int, final string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	// Work next to the cache, so the finished picture is moved, not copied
	// across file systems (a rename between them fails).
	if err := os.MkdirAll(r.CacheDir, 0o700); err != nil {
		return err
	}
	work, err := os.MkdirTemp(r.CacheDir, ".work-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	input, orient, autorotate := src.Path, src.Orientation, false
	var pre []string
	switch src.Format {
	case "video":
		// A frame a second in (the very first is often black).
		pre, autorotate = []string{"-ss", "1"}, true
		orient = 0
	case "heic", "avif":
		orient, autorotate = 0, true // the decoders turn it the right way up
		if r.HeifDec != "" && src.Format == "heic" {
			out := filepath.Join(work, "decoded.png")
			if err := run(ctx, r.HeifDec, src.Path, out); err == nil {
				input = out
			}
		}
	case "raw":
		if tif := r.decodeRAW(ctx, src.Path, px <= 480, work); tif != "" {
			input, orient = tif, 0 // LibRaw turns it the right way up
		} else {
			prev, err := Preview(src.Path)
			if err != nil {
				return err
			}
			input = filepath.Join(work, "preview.jpg")
			if err := os.WriteFile(input, prev, 0o600); err != nil {
				return err
			}
		}
	}
	filters := []string{}
	if f := orientFilter(orient); f != "" {
		filters = append(filters, f)
	}
	// Fit the box, never larger than the picture itself.
	filters = append(filters, fmt.Sprintf("scale=w='min(iw,%d)':h='min(ih,%d)':force_original_aspect_ratio=decrease:flags=lanczos", px, px),
		"format=yuvj420p")
	tmp := filepath.Join(work, "out.jpg")
	args := []string{"-v", "error", "-nostdin", "-y"}
	if !autorotate {
		args = append(args, "-noautorotate")
	}
	args = append(args, pre...)
	// "file:" keeps a path that looks like an option or a protocol a path.
	args = append(args, "-i", "file:"+input, "-frames:v", "1", "-vf", strings.Join(filters, ","), "-q:v", "3", "-f", "image2", "-c:v", "mjpeg", tmp)
	if err := run(ctx, r.FFmpeg, args...); err != nil || !nonEmpty(tmp) {
		if src.Format != "video" {
			return fmt.Errorf("making a picture of %s: %w", filepath.Base(src.Path), err)
		}
		// A clip shorter than a second: its first frame.
		args = append(args[:0], "-v", "error", "-nostdin", "-y", "-i", "file:"+input, "-frames:v", "1", "-vf", strings.Join(filters, ","),
			"-q:v", "3", "-f", "image2", "-c:v", "mjpeg", tmp)
		if err := run(ctx, r.FFmpeg, args...); err != nil {
			return fmt.Errorf("making a picture of %s: %w", filepath.Base(src.Path), err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(final), 0o700); err != nil {
		return err
	}
	return os.Rename(tmp, final)
}

// decodeRAW develops a camera RAW file with LibRaw into a TIFF ("" when
// LibRaw is not installed or cannot read the file). half is faster and
// enough for thumbnails.
func (r *Renderer) decodeRAW(ctx context.Context, file string, half bool, work string) string {
	if r.DcrawEmu == "" {
		return ""
	}
	// dcraw_emu writes next to its input: work on a link in the work folder.
	in := filepath.Join(work, "raw"+strings.ToLower(filepath.Ext(file)))
	if err := os.Symlink(file, in); err != nil {
		return ""
	}
	args := []string{"-w", "-T"}
	if half {
		args = append(args, "-h")
	}
	args = append(args, in)
	if err := run(ctx, r.DcrawEmu, args...); err != nil {
		return ""
	}
	out := in + ".tiff"
	if !nonEmpty(out) {
		return ""
	}
	return out
}

func nonEmpty(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Size() > 0
}

// run runs a tool with arguments, never through a shell.
func run(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = io.Discard, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return fmt.Errorf("%s: %v: %s", filepath.Base(name), err, msg)
	}
	return nil
}
