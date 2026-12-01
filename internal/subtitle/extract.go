package subtitle

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"
)

// IsText reports whether FFmpeg can turn a subtitle codec into WebVTT.
func IsText(codec string) bool {
	switch codec {
	case "subrip", "srt", "webvtt", "ass", "ssa", "mov_text", "text", "microdvd", "subviewer", "jacosub", "sami", "realtext", "stl", "mpl2", "vplayer", "pjs":
		return true
	}
	return false
}

// Extractor converts embedded or non-SRT subtitles to WebVTT with FFmpeg and
// keeps the result in the cache.
type Extractor struct {
	FFmpeg   string
	CacheDir string
	group    singleflight.Group
}

// MaxExtractTime bounds one conversion; an embedded track can only be read
// by going through the whole file.
const MaxExtractTime = 10 * time.Minute

// WebVTT returns the WebVTT text of stream index of file (index -1 converts
// the whole file, for external subtitle files). key identifies the stream
// for the cache; size and mtime of the file invalidate it.
func (x *Extractor) WebVTT(ctx context.Context, key, file string, index int, lang string) ([]byte, error) {
	st, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	name := fmt.Sprintf("%s-%d-%d.vtt", key, st.Size(), st.ModTime().UnixMilli())
	if strings.ContainsAny(key, `/\.`) {
		return nil, fmt.Errorf("bad cache key")
	}
	cached := filepath.Join(x.CacheDir, "subtitles", name)
	if data, err := os.ReadFile(cached); err == nil {
		return data, nil
	}
	v, err, _ := x.group.Do(cached, func() (any, error) {
		// Not tied to one request: a viewer who gives up should not waste
		// the work already done for the next one.
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), MaxExtractTime)
		defer cancel()
		if err := os.MkdirAll(filepath.Dir(cached), 0o700); err != nil {
			return nil, err
		}
		tmp := cached + ".tmp"
		args := []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-y"}
		if index < 0 {
			// External text files: FFmpeg guesses the charset badly, so we
			// read it as UTF-8 after our own conversion.
			raw, err := os.ReadFile(file)
			if err != nil {
				return nil, err
			}
			conv := cached + ".src" + filepath.Ext(file)
			if err := os.WriteFile(conv, ToUTF8(raw, lang), 0o600); err != nil {
				return nil, err
			}
			defer os.Remove(conv)
			args = append(args, "-sub_charenc", "UTF-8", "-i", conv, "-map", "0:s:0")
		} else {
			args = append(args, "-i", file, "-map", "0:"+strconv.Itoa(index))
		}
		args = append(args, "-c:s", "webvtt", "-f", "webvtt", tmp)
		cmd := exec.CommandContext(cctx, x.FFmpeg, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			os.Remove(tmp)
			return nil, fmt.Errorf("convert subtitle: %v: %s", err, strings.TrimSpace(stderr.String()))
		}
		if err := os.Rename(tmp, cached); err != nil {
			return nil, err
		}
		return os.ReadFile(cached)
	})
	if err != nil {
		return nil, err
	}
	return v.([]byte), nil
}
