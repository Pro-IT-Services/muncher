package trickplay

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"muncher/internal/domain"
)

// I-frame video: the thumbnails again, as a small H.264 video of nothing but
// keyframes, one fragment per thumbnail. Apple's players read it through an
// HLS I-frame playlist and show its pictures while the viewer scrubs (Apple
// TV's player has no other way to be given previews). It is made from the
// sheets on first use, in well under a second, and kept next to them.

// IFrameCodecs is the CODECS value of the I-frame video (H.264 Main, level 3.0).
const IFrameCodecs = "avc1.4d401e"

const iframeFile = "iframes.mp4"

// IFrame is one picture's fragment in the I-frame video.
type IFrame struct {
	Offset, Length int64
}

// IFrameSet describes a version's I-frame video.
type IFrameSet struct {
	Path       string
	InitLength int64 // ftyp and moov, from the start of the file
	Frames     []IFrame
	IntervalMs int64
	Width      int
	Height     int
	Size       int64
}

var (
	iframeMu    sync.Mutex // guards the maps below
	iframeCache = map[string]*iframeEntry{}
	iframeLocks = map[string]*sync.Mutex{} // one per file: making one never holds up another
	iframeFails = map[string]time.Time{}   // when making a file last failed
)

// iframeRetry is how long a failure to make a file is remembered, so a
// version FFmpeg cannot handle does not run it again on every request.
const iframeRetry = 10 * time.Minute

func iframeLock(path string) *sync.Mutex {
	iframeMu.Lock()
	defer iframeMu.Unlock()
	l := iframeLocks[path]
	if l == nil {
		l = &sync.Mutex{}
		iframeLocks[path] = l
	}
	return l
}

type iframeEntry struct {
	set     *IFrameSet
	modTime time.Time
	size    int64
}

// IFrames returns the I-frame video of a version's thumbnails, making it
// from the sheets the first time.
func (g *Generator) IFrames(ctx context.Context, t *domain.Trickplay) (*IFrameSet, error) {
	if t == nil || t.ThumbCount <= 0 || t.Width <= 0 || t.Height <= 0 || t.TileCols <= 0 || t.TileRows <= 0 || t.IntervalMs <= 0 {
		return nil, ErrNoVideo
	}
	if strings.ContainsAny(t.VersionID, `/\.`) {
		return nil, ErrNoVideo
	}
	dir := g.Dir(t.VersionID, t.Width)
	path := filepath.Join(dir, iframeFile)

	l := iframeLock(path)
	l.Lock()
	defer l.Unlock()
	st, err := os.Stat(path)
	if err == nil {
		iframeMu.Lock()
		e := iframeCache[path]
		iframeMu.Unlock()
		if e != nil && e.modTime.Equal(st.ModTime()) && e.size == st.Size() {
			return e.set, nil
		}
	} else {
		iframeMu.Lock()
		failed, ok := iframeFails[path]
		iframeMu.Unlock()
		if ok && time.Since(failed) < iframeRetry {
			return nil, ErrNoVideo
		}
		if err := g.makeIFrames(ctx, dir, path, t); err != nil {
			if !errors.Is(err, ErrNoVideo) && ctx.Err() == nil { // not when the viewer left
				iframeMu.Lock()
				iframeFails[path] = time.Now()
				iframeMu.Unlock()
			}
			return nil, err
		}
		if st, err = os.Stat(path); err != nil {
			return nil, err
		}
	}
	set, err := readIFrames(path)
	if err != nil {
		_ = os.Remove(path) // made again next time
		return nil, err
	}
	set.IntervalMs, set.Width, set.Height, set.Size = t.IntervalMs, t.Width, t.Height, st.Size()
	iframeMu.Lock()
	iframeCache[path] = &iframeEntry{set: set, modTime: st.ModTime(), size: st.Size()}
	delete(iframeFails, path)
	iframeMu.Unlock()
	return set, nil
}

func (g *Generator) makeIFrames(ctx context.Context, dir, path string, t *domain.Trickplay) error {
	if _, err := os.Stat(filepath.Join(dir, "0.jpg")); err != nil {
		return ErrNoVideo
	}
	perSheet := t.TileCols * t.TileRows
	interval := float64(t.IntervalMs) / 1000
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	tmp := path + ".tmp"
	// Each sheet becomes its thumbnails again (untile), one every interval,
	// each its own keyframe and its own fragment.
	cmd := exec.CommandContext(cctx, g.FFmpeg, "-hide_banner", "-nostdin", "-loglevel", "error", "-y",
		"-framerate", fmt.Sprintf("1/%g", interval*float64(perSheet)), "-start_number", "0",
		"-i", filepath.Join(dir, "%d.jpg"),
		"-vf", fmt.Sprintf("untile=%dx%d,setpts=N*%g/TB,format=yuv420p", t.TileCols, t.TileRows, interval),
		"-fps_mode", "passthrough", "-frames:v", fmt.Sprint(t.ThumbCount),
		"-c:v", "libx264", "-preset", "veryfast", "-profile:v", "main", "-level", "3.0", "-crf", "30",
		"-g", "1", "-bf", "0", "-x264-params", "keyint=1:scenecut=0",
		"-video_track_timescale", "1000", "-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", tmp)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("i-frame video: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return os.Rename(tmp, path)
}

// readIFrames finds the init part and each moof+mdat fragment of the file.
func readIFrames(path string) (*IFrameSet, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	set := &IFrameSet{Path: path}
	var off int64
	var moof int64 = -1
	head := make([]byte, 16)
	for {
		if _, err := f.ReadAt(head[:8], off); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		size := int64(binary.BigEndian.Uint32(head[:4]))
		kind := string(head[4:8])
		if size == 1 { // 64-bit size
			if _, err := f.ReadAt(head[8:16], off+8); err != nil {
				return nil, err
			}
			size = int64(binary.BigEndian.Uint64(head[8:16]))
		}
		if size < 8 {
			return nil, fmt.Errorf("i-frame video: bad box at %d", off)
		}
		switch kind {
		case "moov":
			set.InitLength = off + size
		case "moof":
			moof = off
		case "mdat":
			if moof >= 0 {
				set.Frames = append(set.Frames, IFrame{Offset: moof, Length: off + size - moof})
				moof = -1
			}
		}
		off += size
	}
	if set.InitLength == 0 || len(set.Frames) == 0 {
		return nil, fmt.Errorf("i-frame video: no pictures in %s", path)
	}
	return set, nil
}

// Playlist is the HLS I-frame playlist of the set; uri is how the video is
// named in it.
func (s *IFrameSet) Playlist(uri string) []byte {
	var b bytes.Buffer
	step := float64(s.IntervalMs) / 1000
	fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:%d\n#EXT-X-PLAYLIST-TYPE:VOD\n", int(step+0.999))
	b.WriteString("#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-INDEPENDENT-SEGMENTS\n#EXT-X-I-FRAMES-ONLY\n")
	fmt.Fprintf(&b, "#EXT-X-MAP:URI=\"%s\",BYTERANGE=\"%d@0\"\n", uri, s.InitLength)
	for _, f := range s.Frames {
		fmt.Fprintf(&b, "#EXTINF:%.3f,\n#EXT-X-BYTERANGE:%d@%d\n%s\n", step, f.Length, f.Offset, uri)
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return b.Bytes()
}

// Bandwidth is the I-frame stream's peak bits per second, as the master
// playlist states it.
func (s *IFrameSet) Bandwidth() int64 {
	var most int64
	for _, f := range s.Frames {
		most = max(most, f.Length)
	}
	return max(most*8*1000/max(s.IntervalMs, 1), 1000)
}
