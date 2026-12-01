// Package subtitle converts text subtitles for browsers, which only accept
// WebVTT. Image subtitles and ASS styling need FFmpeg (a later phase).
package subtitle

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// centralEuropean lists languages whose old subtitle files are usually
// Windows-1250 rather than Windows-1252.
var centralEuropean = map[string]bool{
	"cs": true, "cz": true, "ces": true, "cze": true, "czech": true,
	"sk": true, "slk": true, "slo": true, "slovak": true,
	"pl": true, "pol": true, "polish": true,
	"hu": true, "hun": true, "hungarian": true,
	"sl": true, "slv": true, "hr": true, "hrv": true, "bs": true, "sr": true, "ro": true, "ron": true, "rum": true,
}

// ToUTF8 returns text as UTF-8. Files that are not valid UTF-8 are decoded as
// Windows-1250 for Central European languages and Windows-1252 otherwise.
func ToUTF8(data []byte, lang string) []byte {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if utf8.Valid(data) {
		return data
	}
	dec := charmap.Windows1252.NewDecoder()
	if centralEuropean[strings.ToLower(lang)] {
		dec = charmap.Windows1250.NewDecoder()
	}
	out, err := dec.Bytes(data)
	if err != nil {
		return bytes.ToValidUTF8(data, []byte("�"))
	}
	return out
}

var srtTime = regexp.MustCompile(`(\d{1,2}:\d{2}:\d{2}),(\d{3})`)

// SRTToVTT converts SubRip to WebVTT.
func SRTToVTT(data []byte, lang string) []byte {
	text := string(ToUTF8(data, lang))
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	for _, block := range strings.Split(strings.TrimSpace(text), "\n\n") {
		lines := strings.Split(strings.TrimSpace(block), "\n")
		// Drop the numeric cue index; keep the timing line and the text.
		if len(lines) > 1 && !strings.Contains(lines[0], "-->") {
			lines = lines[1:]
		}
		if len(lines) == 0 || !strings.Contains(lines[0], "-->") {
			continue
		}
		lines[0] = srtTime.ReplaceAllString(lines[0], "$1.$2")
		for i := 1; i < len(lines); i++ {
			// A blank line would end the cue early in WebVTT.
			if strings.TrimSpace(lines[i]) == "" {
				lines[i] = " "
			}
		}
		b.WriteString(strings.Join(lines, "\n"))
		b.WriteString("\n\n")
	}
	return []byte(b.String())
}

// VTT normalises a WebVTT file's encoding and line endings.
func VTT(data []byte, lang string) []byte {
	text := string(ToUTF8(data, lang))
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(text, "WEBVTT") {
		text = "WEBVTT\n\n" + text
	}
	return []byte(text)
}

// BrowserReady reports whether an external subtitle codec can be served as WebVTT.
func BrowserReady(codec string) bool { return codec == "subrip" || codec == "webvtt" }
