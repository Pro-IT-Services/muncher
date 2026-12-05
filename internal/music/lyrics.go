package music

import (
	"bytes"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"muncher/internal/subtitle"
)

// Lyrics come from a .lrc or .txt file next to the song, or from the song's
// own tags. They are untrusted text: sizes are capped, encodings are
// settled, and the result is plain strings for the client to show as text.

// Limits on what is read and kept.
const (
	MaxLyricsBytes = 512 << 10 // a file or tag larger than this is cut off
	MaxLyricsLines = 5000
	maxKeptBytes   = 1 << 20 // all lines together, repeated stamps counted each time
	maxLineRunes   = 2000
	maxStampsLine  = 8 // timestamps in front of one line ([00:10.0][01:20.0]…)
)

// Line is one line of lyrics. StartMs is -1 in unsynced lyrics.
type Line struct {
	StartMs int64
	Text    string
}

// Lyrics is a song's words.
type Lyrics struct {
	Synced bool
	Lines  []Line
	// ID tags of an LRC file ([ti:], [ar:], [al:]).
	Title, Artist, Album string
}

// Empty reports whether there is nothing to show.
func (l *Lyrics) Empty() bool {
	for _, ln := range l.Lines {
		if strings.TrimSpace(ln.Text) != "" {
			return false
		}
	}
	return true
}

// DecodeText turns a lyrics file into UTF-8: a UTF-8 or UTF-16 byte order
// mark is honoured, text that is not valid UTF-8 is read as Windows-1252.
// Only the first MaxLyricsBytes are used.
func DecodeText(data []byte) string {
	if len(data) > MaxLyricsBytes {
		data = data[:MaxLyricsBytes]
	}
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}), bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		le := data[0] == 0xff
		data = data[2:]
		u := make([]uint16, 0, len(data)/2)
		for i := 0; i+1 < len(data); i += 2 {
			if le {
				u = append(u, uint16(data[i])|uint16(data[i+1])<<8)
			} else {
				u = append(u, uint16(data[i])<<8|uint16(data[i+1]))
			}
		}
		return string(utf16.Decode(u))
	}
	return string(subtitle.ToUTF8(data, ""))
}

// ReadText reads at most MaxLyricsBytes from r and decodes them.
func ReadText(r io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxLyricsBytes))
	if err != nil {
		return "", err
	}
	return DecodeText(data), nil
}

// clean drops control characters (except tab) and invalid UTF-8, and makes
// every line break "\n".
func clean(s string) string {
	s = strings.TrimPrefix(s, "\ufeff")
	s = strings.ToValidUTF8(s, "�")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case unicode.IsControl(r), r == ' ', r == ' ', r == '‮': // bidi override too
			return -1
		}
		return r
	}, s)
}

var (
	// [mm:ss], [mm:ss.x], [mm:ss.xx], [mm:ss.xxx], [mm:ss:xx]
	stampMinSec = regexp.MustCompile(`^(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?$`)
	// [h:mm:ss.xx]; without the fraction, "a:b:c" is minutes, seconds and hundredths
	stampHour = regexp.MustCompile(`^(\d{1,2}):(\d{2}):(\d{2})\.(\d{1,3})$`)
	// Enhanced LRC word times: <mm:ss.xx>
	wordStamp = regexp.MustCompile(`<\d{1,3}:\d{1,2}(?:[.:]\d{1,3})?>`)
	idTag     = regexp.MustCompile(`^([A-Za-z]{2,8}):(.*)$`)
)

const maxStampMs = 24 * 3600 * 1000

func fraction(f string) int64 {
	if f == "" {
		return 0
	}
	n, _ := strconv.Atoi(f)
	switch len(f) {
	case 1:
		return int64(n) * 100
	case 2:
		return int64(n) * 10
	}
	return int64(n)
}

// stamp reads the inside of a [...] as a time in ms.
func stamp(s string) (int64, bool) {
	if m := stampHour.FindStringSubmatch(s); m != nil {
		h, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		se, _ := strconv.Atoi(m[3])
		if mi >= 60 || se >= 60 {
			return 0, false
		}
		return int64(h*3600+mi*60+se)*1000 + fraction(m[4]), true
	}
	if m := stampMinSec.FindStringSubmatch(s); m != nil {
		mi, _ := strconv.Atoi(m[1])
		se, _ := strconv.Atoi(m[2])
		if se >= 60 {
			return 0, false
		}
		ms := int64(mi*60+se)*1000 + fraction(m[3])
		return ms, ms <= maxStampMs
	}
	return 0, false
}

func tidyLine(s string) string {
	s = wordStamp.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > maxLineRunes {
		s = string([]rune(s)[:maxLineRunes])
	}
	return s
}

// ParseLRC reads LRC: lines with one or more [mm:ss.xx] stamps, ID tags
// ([ti:], [ar:], [al:], [offset:±ms]) and enhanced word times (<mm:ss.xx>,
// dropped). ok is false when no line has a stamp.
func ParseLRC(text string) (l *Lyrics, ok bool) {
	text = clean(text)
	l = &Lyrics{Synced: true}
	var offset int64
	n, kept := 0, 0
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		var stamps []int64
		for strings.HasPrefix(line, "[") {
			end := strings.IndexByte(line, ']')
			if end < 0 {
				break
			}
			inner := line[1:end]
			if ms, isTime := stamp(strings.TrimSpace(inner)); isTime {
				if len(stamps) < maxStampsLine {
					stamps = append(stamps, ms)
				}
				line = strings.TrimLeft(line[end+1:], " \t")
				continue
			}
			if m := idTag.FindStringSubmatch(inner); m != nil && len(stamps) == 0 {
				v := strings.TrimSpace(m[2])
				switch strings.ToLower(m[1]) {
				case "ti":
					l.Title = tidyLine(v)
				case "ar":
					l.Artist = tidyLine(v)
				case "al":
					l.Album = tidyLine(v)
				case "offset":
					if o, err := strconv.ParseInt(v, 10, 64); err == nil && o > -maxStampMs && o < maxStampMs {
						offset = o
					}
				}
				line = ""
			}
			break
		}
		if len(stamps) == 0 {
			continue
		}
		text := tidyLine(line)
		for _, ms := range stamps {
			if n >= MaxLyricsLines || kept+len(text) > maxKeptBytes {
				break
			}
			l.Lines = append(l.Lines, Line{StartMs: ms, Text: text})
			n++
			kept += len(text)
		}
	}
	if len(l.Lines) == 0 {
		return nil, false
	}
	// A positive [offset:] makes the words come sooner.
	for i := range l.Lines {
		l.Lines[i].StartMs = max(0, l.Lines[i].StartMs-offset)
	}
	sort.SliceStable(l.Lines, func(i, j int) bool { return l.Lines[i].StartMs < l.Lines[j].StartMs })
	return l, true
}

// ParsePlain reads unsynced lyrics: one line each, a blank line between
// verses kept (but not several), blank lines at the ends dropped.
func ParsePlain(text string) *Lyrics {
	l := &Lyrics{}
	blank, kept := true, 0
	for _, raw := range strings.Split(clean(text), "\n") {
		line := tidyLine(raw)
		if line == "" {
			if blank {
				continue
			}
			blank = true
		} else {
			blank = false
		}
		if len(l.Lines) >= MaxLyricsLines || kept+len(line) > maxKeptBytes {
			break
		}
		l.Lines = append(l.Lines, Line{StartMs: -1, Text: line})
		kept += len(line)
	}
	for len(l.Lines) > 0 && l.Lines[len(l.Lines)-1].Text == "" {
		l.Lines = l.Lines[:len(l.Lines)-1]
	}
	return l
}

// Parse reads lyrics in either form: synced when the text has stamps.
func Parse(text string) *Lyrics {
	if l, ok := ParseLRC(text); ok {
		return l
	}
	return ParsePlain(text)
}

// EmbeddedLyrics finds the lyrics in a file's tags (as ffprobe reports
// them): LYRICS, UNSYNCEDLYRICS, ID3's USLT (ffprobe names it lyrics or
// lyrics-eng) and the like. Empty when there are none.
func EmbeddedLyrics(raw map[string]string) string {
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys) // the same file gives the same answer every time
	best, bestRank := "", 99
	for _, k := range keys {
		v := raw[k]
		if strings.TrimSpace(v) == "" {
			continue
		}
		rank := 99
		switch f := key(k); {
		case f == "lyrics":
			rank = 0
		case f == "unsyncedlyrics":
			rank = 1
		case f == "uslt" || f == "sylt":
			rank = 2
		case strings.HasPrefix(f, "lyrics") || strings.HasPrefix(f, "unsyncedlyrics") || strings.HasPrefix(f, "uslt"):
			rank = 3 // lyrics-eng, USLT:eng …
		}
		if rank < bestRank {
			best, bestRank = v, rank
		}
	}
	if len(best) > MaxLyricsBytes {
		best = best[:MaxLyricsBytes]
	}
	return best
}
