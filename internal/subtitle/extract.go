package subtitle

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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

// IsStyled reports whether a subtitle codec carries styling, positions and
// animation (SubStation Alpha) that WebVTT cannot express: players draw
// these themselves with libass.
func IsStyled(codec string) bool { return codec == "ass" || codec == "ssa" }

// Extractor converts embedded or non-SRT subtitles to WebVTT or ASS with
// FFmpeg, takes out the fonts a video file carries, and keeps the results in
// the cache.
type Extractor struct {
	FFmpeg   string
	FFprobe  string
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
	return x.convert(ctx, key, file, index, lang, "webvtt", "vtt")
}

// ASS returns a SubStation Alpha track as ASS text, styles and all, for
// players that draw it themselves. ASS tracks are copied as they are; SSA
// is converted.
func (x *Extractor) ASS(ctx context.Context, key, file string, index int, lang, codec string) ([]byte, error) {
	enc := "ass"
	if codec == "ass" && index >= 0 {
		enc = "copy"
	}
	return x.convert(ctx, key, file, index, lang, enc, "ass")
}

func (x *Extractor) convert(ctx context.Context, key, file string, index int, lang, enc, ext string) ([]byte, error) {
	if strings.ContainsAny(key, `/\.`) {
		return nil, fmt.Errorf("bad cache key")
	}
	st, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	name := fmt.Sprintf("%s-%d-%d.%s", key, st.Size(), st.ModTime().UnixMilli(), ext)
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
			raw, err := readSubtitleFile(file)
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
		args = append(args, "-c:s", enc, "-f", map[string]string{"vtt": "webvtt", "ass": "ass"}[ext], tmp)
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

// Font is a font file a video carries for its styled subtitles (Matroska
// attachments, as anime releases ship them).
type Font struct {
	Index int    // the attachment's stream number in the file
	Name  string // its file name, as the file says
	Path  string // where the extracted copy lies in the cache
}

// MaxFonts and MaxFontSize bound what is taken out of one file.
const (
	MaxFonts    = 200
	MaxFontSize = 64 << 20
)

// Fonts takes the fonts out of file (once; key identifies the file for the
// cache) and lists them. Other attachments (cover pictures) are left.
func (x *Extractor) Fonts(ctx context.Context, key, file string) ([]Font, error) {
	if strings.ContainsAny(key, `/\.`) {
		return nil, fmt.Errorf("bad cache key")
	}
	st, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(x.CacheDir, "fonts", fmt.Sprintf("%s-%d-%d", key, st.Size(), st.ModTime().UnixMilli()))
	list := filepath.Join(dir, "fonts.json")
	read := func() ([]Font, error) {
		data, err := os.ReadFile(list)
		if err != nil {
			return nil, err
		}
		var fonts []Font
		if err := json.Unmarshal(data, &fonts); err != nil {
			return nil, err
		}
		return fonts, nil
	}
	if fonts, err := read(); err == nil {
		return fonts, nil
	}
	_, err, _ = x.group.Do(list, func() (any, error) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		atts, err := x.attachments(cctx, file)
		if err != nil {
			return nil, err
		}
		tmp := dir + ".tmp"
		os.RemoveAll(tmp)
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			return nil, err
		}
		fonts := []Font{}
		// Each font goes to a name we choose: the names in the file are not
		// trusted as paths.
		args := []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-y"}
		for _, a := range atts {
			if len(fonts) == MaxFonts {
				break
			}
			if !isFont(a.name, a.mime) {
				continue
			}
			out := filepath.Join(tmp, strconv.Itoa(a.index)+".font")
			args = append(args, "-dump_attachment:"+strconv.Itoa(a.index), out)
			fonts = append(fonts, Font{Index: a.index, Name: filepath.Base(a.name), Path: filepath.Join(dir, strconv.Itoa(a.index)+".font")})
		}
		if len(fonts) > 0 {
			// FFmpeg writes the attachments when it opens the input, then
			// complains that there is no output; that complaint is expected.
			args = append(args, "-i", file)
			cmd := exec.CommandContext(cctx, x.FFmpeg, args...)
			_ = cmd.Run()
		}
		kept := fonts[:0]
		for _, f := range fonts {
			info, err := os.Stat(filepath.Join(tmp, strconv.Itoa(f.Index)+".font"))
			if err == nil && info.Size() > 0 && info.Size() <= MaxFontSize {
				kept = append(kept, f)
			}
		}
		data, _ := json.Marshal(kept)
		if err := os.WriteFile(filepath.Join(tmp, "fonts.json"), data, 0o600); err != nil {
			return nil, err
		}
		os.RemoveAll(dir)
		return nil, os.Rename(tmp, dir)
	})
	if err != nil {
		return nil, err
	}
	return read()
}

type attachment struct {
	index      int
	name, mime string
}

func (x *Extractor) attachments(ctx context.Context, file string) ([]attachment, error) {
	if x.FFprobe == "" {
		return nil, fmt.Errorf("ffprobe not found")
	}
	out, err := exec.CommandContext(ctx, x.FFprobe, "-v", "error", "-select_streams", "t",
		"-show_entries", "stream=index:stream_tags=filename,mimetype", "-of", "json", file).Output()
	if err != nil {
		return nil, fmt.Errorf("list attachments: %w", err)
	}
	var res struct {
		Streams []struct {
			Index int               `json:"index"`
			Tags  map[string]string `json:"tags"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, err
	}
	var atts []attachment
	for _, s := range res.Streams {
		tag := func(k string) string {
			for key, v := range s.Tags {
				if strings.EqualFold(key, k) {
					return v
				}
			}
			return ""
		}
		atts = append(atts, attachment{index: s.Index, name: tag("filename"), mime: tag("mimetype")})
	}
	return atts, nil
}

// isFont tells fonts from other attachments by their type or file name.
func isFont(name, mime string) bool {
	mime = strings.ToLower(mime)
	if strings.Contains(mime, "font") || strings.Contains(mime, "opentype") || strings.Contains(mime, "truetype") || mime == "application/x-font" {
		return true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".ttf", ".otf", ".ttc", ".otc", ".woff", ".woff2":
		return true
	}
	return false
}

// MaxSubtitleFile is the largest external subtitle file read into memory.
const MaxSubtitleFile = 20 << 20

// readSubtitleFile reads a regular file of at most MaxSubtitleFile bytes.
func readSubtitleFile(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > MaxSubtitleFile {
		return nil, fmt.Errorf("subtitle file %s is not a regular file of at most %d MiB", filepath.Base(file), MaxSubtitleFile>>20)
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxSubtitleFile+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxSubtitleFile {
		return nil, fmt.Errorf("subtitle file %s is larger than %d MiB", filepath.Base(file), MaxSubtitleFile>>20)
	}
	return raw, nil
}
