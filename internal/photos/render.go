package photos

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	FFprobe  string // reads how a HEIC's tiles fit together; found next to FFmpeg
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
	if p := filepath.Join(filepath.Dir(ffmpeg), "ffprobe"+filepath.Ext(ffmpeg)); nonEmpty(p) {
		r.FFprobe = p
	} else if p, err := exec.LookPath("ffprobe"); err == nil {
		r.FFprobe = p
	}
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
	grid := ""
	switch src.Format {
	case "video":
		// A frame a second in (the very first is often black).
		pre, autorotate = []string{"-ss", "1"}, true
		orient = 0
	case "heic", "avif":
		decoded := false
		if r.HeifDec != "" && src.Format == "heic" {
			out := filepath.Join(work, "decoded.png")
			if err := run(ctx, r.HeifDec, src.Path, out); err == nil {
				input, orient, decoded = out, 0, true // libheif turns it the right way up
			}
		}
		if !decoded {
			// FFmpeg alone: phones store the picture as a grid of tiles,
			// joined here; it is turned upright once, as a whole.
			grid = r.tileGrid(ctx, src.Path)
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
	if grid != "" {
		filters = append(filters, grid)
	}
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
	args = append(args, "-i", "file:"+input)
	if grid != "" {
		args = append(args, "-filter_complex", strings.Join(filters, ",")+"[out]", "-map", "[out]")
	} else {
		args = append(args, "-vf", strings.Join(filters, ","))
	}
	args = append(args, "-frames:v", "1", "-update", "1", "-q:v", "3", "-f", "image2", "-c:v", "mjpeg", tmp)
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

// tileGrid describes how to join a HEIF picture's tiles with FFmpeg: the
// tiles stacked at their places and cropped to the picture ("" when the
// picture is not tiled, or FFprobe cannot tell).
func (r *Renderer) tileGrid(ctx context.Context, file string) string {
	if r.FFprobe == "" {
		return ""
	}
	cmd := exec.CommandContext(ctx, r.FFprobe, "-v", "error", "-show_stream_groups", "-of", "json", "file:"+file)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	var probe struct {
		Groups []struct {
			Type       string `json:"type"`
			Components []struct {
				Width, Height int
				HOff          int `json:"horizontal_offset"`
				VOff          int `json:"vertical_offset"`
				Tiles         []struct {
					Stream int `json:"stream_index"`
					X      int `json:"tile_horizontal_offset"`
					Y      int `json:"tile_vertical_offset"`
				} `json:"subcomponents"`
			} `json:"components"`
		} `json:"stream_groups"`
	}
	if json.Unmarshal(out, &probe) != nil {
		return ""
	}
	for _, g := range probe.Groups {
		if g.Type != "Tile Grid" || len(g.Components) == 0 {
			continue
		}
		c := g.Components[0]
		if len(c.Tiles) < 2 || len(c.Tiles) > 1024 || c.Width <= 0 || c.Height <= 0 {
			return ""
		}
		var ins, layout strings.Builder
		for i, t := range c.Tiles {
			fmt.Fprintf(&ins, "[0:%d]", t.Stream)
			if i > 0 {
				layout.WriteByte('|')
			}
			fmt.Fprintf(&layout, "%d_%d", t.X, t.Y)
		}
		return fmt.Sprintf("%sxstack=inputs=%d:layout=%s:fill=black,crop=%d:%d:%d:%d", ins.String(), len(c.Tiles), layout.String(),
			c.Width, c.Height, c.HOff, c.VOff)
	}
	return ""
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
