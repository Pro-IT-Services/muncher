// Package hls runs playback sessions: it starts FFmpeg for remuxes and
// transcodes, serves the playlist and chunks, restarts FFmpeg when the
// viewer seeks far ahead, pauses it when it is far ahead of the viewer, and
// cleans up sessions nobody watches any more.
package hls

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"muncher/internal/playback/transcode"
)

// Index is the keyframe positions of a file's video, in seconds from the
// start of the file (the same clock FFmpeg uses with -start_at_zero).
type Index struct {
	Size      int64     `json:"size"`
	Mtime     int64     `json:"mtime"`
	Duration  float64   `json:"duration"`
	Keyframes []float64 `json:"keyframes"`
}

// KeyframeTimeout limits how long reading a file's keyframes may take at
// playback start; beyond it the video is transcoded instead of copied.
const KeyframeTimeout = 45 * time.Second

// LoadIndex returns the keyframe index of a file, from the cache or by
// reading the file's packets with ffprobe (no decoding).
func LoadIndex(ctx context.Context, ffprobe, cacheDir, fileID, path string) (*Index, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	cache := filepath.Join(cacheDir, "keyframes", fileID+".json")
	if raw, err := os.ReadFile(cache); err == nil {
		var ix Index
		if json.Unmarshal(raw, &ix) == nil && ix.Size == st.Size() && ix.Mtime == st.ModTime().UnixMilli() && len(ix.Keyframes) > 0 {
			return &ix, nil
		}
	}
	ix, err := readIndex(ctx, ffprobe, path)
	if err != nil {
		return nil, err
	}
	ix.Size, ix.Mtime = st.Size(), st.ModTime().UnixMilli()
	if raw, err := json.Marshal(ix); err == nil {
		_ = os.MkdirAll(filepath.Dir(cache), 0o700)
		tmp := cache + ".tmp"
		if os.WriteFile(tmp, raw, 0o600) == nil {
			_ = os.Rename(tmp, cache)
		}
	}
	return ix, nil
}

func readIndex(ctx context.Context, ffprobe, path string) (*Index, error) {
	ctx, cancel := context.WithTimeout(ctx, KeyframeTimeout)
	defer cancel()
	// Start time and duration of the container first.
	out, err := exec.CommandContext(ctx, ffprobe, "-v", "error", "-show_entries", "format=start_time,duration",
		"-of", "default=noprint_wrappers=1", "-i", path).Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe: %w", err)
	}
	var start, duration float64
	for _, line := range strings.Split(string(out), "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			continue
		}
		switch k {
		case "start_time":
			start = f
		case "duration":
			duration = f
		}
	}
	cmd := exec.CommandContext(ctx, ffprobe, "-v", "error", "-select_streams", "v:0",
		"-show_entries", "packet=pts_time,flags", "-of", "csv=p=0", "-i", path)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var keys []float64
	sc := bufio.NewScanner(pipe)
	for sc.Scan() {
		line := sc.Bytes()
		ts, flags, ok := bytes.Cut(line, []byte(","))
		if !ok || len(flags) == 0 || flags[0] != 'K' {
			continue
		}
		t, err := strconv.ParseFloat(string(ts), 64)
		if err != nil {
			continue
		}
		keys = append(keys, t-start)
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("reading keyframes took longer than %s", KeyframeTimeout)
		}
		return nil, fmt.Errorf("ffprobe packets: %w", err)
	}
	sort.Float64s(keys)
	// Drop duplicates and keyframes before the start (open-GOP leftovers).
	clean := keys[:0]
	for _, k := range keys {
		if k < 0 {
			continue
		}
		if len(clean) > 0 && k-clean[len(clean)-1] < 0.0005 {
			continue
		}
		clean = append(clean, k)
	}
	if len(clean) == 0 {
		return nil, errors.New("no keyframes found")
	}
	if duration <= clean[len(clean)-1] {
		duration = clean[len(clean)-1] + 1
	}
	return &Index{Duration: duration, Keyframes: clean}, nil
}

// Chunk is one HLS segment.
type Chunk struct {
	Start    float64
	Duration float64
}

// CopySchedule: one chunk per keyframe interval (copied video can only be
// cut at keyframes, and FFmpeg numbers its chunks the same way).
func CopySchedule(ix *Index) []Chunk {
	keys := ix.Keyframes
	out := make([]Chunk, 0, len(keys))
	for i, k := range keys {
		end := ix.Duration
		if i+1 < len(keys) {
			end = keys[i+1]
		}
		if end-k <= 0 {
			continue
		}
		out = append(out, Chunk{Start: k, Duration: end - k})
	}
	return out
}

// TranscodeSchedule: fixed-length chunks.
func TranscodeSchedule(duration float64) []Chunk {
	if !(duration > 0 && duration <= MaxDuration) { // NaN, negative or absurd
		return nil
	}
	n := int(math.Ceil(duration / transcode.SegmentSeconds))
	if n < 1 {
		n = 1
	}
	out := make([]Chunk, n)
	for i := range out {
		start := float64(i * transcode.SegmentSeconds)
		out[i] = Chunk{Start: start, Duration: math.Min(transcode.SegmentSeconds, duration-start)}
	}
	if out[n-1].Duration <= 0 {
		out = out[:n-1]
	}
	return out
}

// ChunkAt returns the chunk containing a position.
func ChunkAt(chunks []Chunk, pos float64) int {
	i := sort.Search(len(chunks), func(i int) bool { return chunks[i].Start > pos }) - 1
	return max(i, 0)
}
