// Package trickplay makes seek preview thumbnails: JPEG sheets of
// Cols×Rows thumbnails, one every Interval, kept in the cache. Only
// keyframes are decoded, so a two-hour film takes seconds to a minute.
package trickplay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"muncher/internal/fsroot"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/playback/decision"
	"muncher/internal/probe"
)

// Layout of the thumbnails.
const (
	Width    = 320
	Interval = 10 * time.Second
	Cols     = 10
	Rows     = 10
)

// ErrNoVideo is returned for versions without a playable video file.
var ErrNoVideo = errors.New("no video to make thumbnails from")

// Generator makes and finds thumbnail sheets.
type Generator struct {
	FFmpeg   string
	CacheDir string
	Store    db.Store
	Log      *slog.Logger
}

// Dir is where a version's sheets of one width are kept.
func (g *Generator) Dir(versionID string, width int) string {
	return filepath.Join(g.CacheDir, "trickplay", versionID, strconv.Itoa(width))
}

// Sheet returns the path of sheet n, checking it exists.
func (g *Generator) Sheet(versionID string, width, n int) (string, error) {
	if n < 0 || n > 100000 || strings.ContainsAny(versionID, `/\.`) {
		return "", db.ErrNotFound
	}
	p := filepath.Join(g.Dir(versionID, width), strconv.Itoa(n)+".jpg")
	if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
		return "", db.ErrNotFound
	}
	return p, nil
}

// Generate makes the thumbnails of a version from its first present file.
func (g *Generator) Generate(ctx context.Context, versionID string) error {
	v, err := g.Store.Media().GetVersion(ctx, versionID)
	if err != nil {
		return err
	}
	files, err := g.Store.Media().ListFilesByVersion(ctx, v.ID)
	if err != nil {
		return err
	}
	var file *domain.MediaFile
	for _, f := range files {
		if f.MissingSince == nil && f.ProbeError == "" {
			file = f
			break
		}
	}
	if file == nil {
		return ErrNoVideo
	}
	durMs := int64(0)
	switch {
	case file.DurationMs != nil:
		durMs = *file.DurationMs
	case v.DurationMs != nil && len(files) == 1:
		durMs = *v.DurationMs
	}
	if durMs <= 0 {
		return ErrNoVideo
	}
	streams, err := g.Store.Media().ListStreams(ctx, file.ID)
	if err != nil {
		return err
	}
	src := decision.FromStreams(file, streams)
	if src.Video == nil || src.Video.Width <= 0 || src.Video.Height <= 0 {
		// Record an empty set so the version is not tried again.
		return g.Store.Playback().SetTrickplay(ctx, &domain.Trickplay{VersionID: v.ID, Width: Width, Height: 0,
			IntervalMs: Interval.Milliseconds(), TileCols: Cols, TileRows: Rows, ThumbCount: 0, FileID: file.ID})
	}
	height := int(math.Round(float64(Width)*float64(src.Video.Height)/float64(src.Video.Width))) &^ 1
	height = max(height, 2)
	count := int(math.Ceil(float64(durMs) / float64(Interval.Milliseconds())))

	final := g.Dir(v.ID, Width)
	tmp := final + ".tmp"
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	// Hours of video take a while; never longer than this.
	cctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	vf := fmt.Sprintf("fps=1/%d:round=down,scale=%d:%d:flags=bicubic,format=yuvj420p,tile=%dx%d",
		int(Interval.Seconds()), Width, height, Cols, Rows)
	// The input is opened inside its library folder and handed to FFmpeg as
	// a descriptor (a Blu-ray folder: its checked real path).
	lib, err := g.Store.Libraries().Get(ctx, file.LibraryID)
	if err != nil {
		return err
	}
	pin, err := fsroot.Pin(lib.Paths, file.Path)
	if err != nil {
		return err
	}
	defer pin.Close()
	input := pin.Path
	if pin.File == nil {
		input = probe.Input(pin.Path)
	}
	cmd := exec.CommandContext(cctx, g.FFmpeg, "-hide_banner", "-nostdin", "-loglevel", "error",
		"-skip_frame", "nokey", "-i", input, "-map", fmt.Sprintf("0:%d", src.Video.Index),
		"-an", "-sn", "-dn", "-vf", vf, "-fps_mode", "passthrough", "-q:v", "5", "-start_number", "0",
		filepath.Join(tmp, "%d.jpg"))
	cmd.ExtraFiles = pin.Extra()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	started := time.Now()
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("thumbnails: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	sheets, _ := filepath.Glob(filepath.Join(tmp, "*.jpg"))
	if len(sheets) == 0 {
		return fmt.Errorf("thumbnails: FFmpeg made no images")
	}
	// The last sheet may hold fewer thumbnails than planned when the file
	// ends early; never claim more than were made.
	count = min(count, len(sheets)*Cols*Rows)
	_ = os.RemoveAll(final)
	if err := os.MkdirAll(filepath.Dir(final), 0o700); err != nil {
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		return err
	}
	if g.Log != nil {
		g.Log.Info("thumbnails made", "version", v.ID, "sheets", len(sheets), "ms", time.Since(started).Milliseconds())
	}
	return g.Store.Playback().SetTrickplay(ctx, &domain.Trickplay{VersionID: v.ID, Width: Width, Height: height,
		IntervalMs: Interval.Milliseconds(), TileCols: Cols, TileRows: Rows, ThumbCount: count, FileID: file.ID})
}

// GenerateMissing makes thumbnails for every version that has none, newest
// first. One failure does not stop the rest; it is retried next time.
func (g *Generator) GenerateMissing(ctx context.Context, progress func(float64)) error {
	failed := map[string]bool{}
	done := 0
	for {
		ids, err := g.Store.Playback().VersionsWithoutTrickplay(ctx, 50)
		if err != nil {
			return err
		}
		var todo []string
		for _, id := range ids {
			if !failed[id] {
				todo = append(todo, id)
			}
		}
		if len(todo) == 0 {
			return nil
		}
		for _, id := range todo {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := g.Generate(ctx, id); err != nil {
				failed[id] = true
				if g.Log != nil && !errors.Is(err, ErrNoVideo) {
					g.Log.Warn("thumbnails failed", "version", id, "err", err)
				}
			}
			done++
			if progress != nil {
				progress(float64(done) / float64(done+len(ids)))
			}
		}
	}
}
