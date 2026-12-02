// Package music works out where an audio file belongs: its artist, album
// and track. File tags come first; folder and file names fill what the tags
// leave out (Artist/Album (2001)/01 - Title.flac).
package music

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Names used when neither tags nor folders say.
const (
	VariousArtists = "Various Artists"
	UnknownArtist  = "Unknown Artist"
	UnknownAlbum   = "Unknown Album"
)

// Track is what is known about one audio file.
type Track struct {
	Title       string
	Artists     []string // the track's artists; the first is the main one
	AlbumArtist string
	Album       string
	Number      int // track number on its disc
	Disc        int
	Year        int
	Date        string // YYYY-MM-DD when the tags have a full date
	Genres      []string
	Compilation bool

	// MusicBrainz ids from tags written by Picard and similar taggers.
	MBRecording    string
	MBRelease      string
	MBReleaseGroup string
	MBArtist       string
	MBAlbumArtist  string
}

// key folds a tag name: "MusicBrainz Album Id", "MUSICBRAINZ_ALBUMID" and
// "musicbrainz_albumid" are the same tag.
func key(k string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(k) {
		if r != ' ' && r != '_' && r != '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

type tagSet map[string]string

func (t tagSet) get(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(t[k]); v != "" {
			return v
		}
	}
	return ""
}

// split separates a multi-value tag. Only ";" and NUL separate: "AC/DC" and
// "Simon & Garfunkel" are single names.
func split(v string, extra ...string) []string {
	seps := append([]string{";", "\x00"}, extra...)
	parts := []string{v}
	for _, sep := range seps {
		var next []string
		for _, p := range parts {
			next = append(next, strings.Split(p, sep)...)
		}
		parts = next
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" && !seen[strings.ToLower(p)] {
			seen[strings.ToLower(p)] = true
			out = append(out, p)
		}
	}
	return out
}

var (
	numRE  = regexp.MustCompile(`^\s*(\d+)`)
	dateRE = regexp.MustCompile(`^(\d{4})(?:-(\d{2})-(\d{2}))?`)
	mbidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// leadingInt reads "3" from "3/12" or "03".
func leadingInt(v string) int {
	m := numRE.FindStringSubmatch(v)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	if n > 9999 {
		return 0
	}
	return n
}

func mbid(v string) string {
	for _, p := range split(v, "/") {
		p = strings.ToLower(p)
		if mbidRE.MatchString(p) {
			return p
		}
	}
	return ""
}

// FromTags reads a file's tags (as ffprobe reports them).
func FromTags(raw map[string]string) Track {
	t := tagSet{}
	for k, v := range raw {
		t[key(k)] = v
	}
	var tr Track
	tr.Title = t.get("title")
	if many := t.get("artists"); many != "" {
		tr.Artists = split(many)
	} else {
		tr.Artists = split(t.get("artist"))
	}
	tr.AlbumArtist = t.get("albumartist", "albumartists")
	if as := split(tr.AlbumArtist); len(as) > 0 {
		tr.AlbumArtist = as[0]
	}
	tr.Album = t.get("album")
	tr.Number = leadingInt(t.get("track", "tracknumber", "trck"))
	tr.Disc = leadingInt(t.get("disc", "discnumber", "disk", "tpos"))
	if m := dateRE.FindStringSubmatch(t.get("date", "year", "originaldate", "originalyear", "tdrc", "tyer")); m != nil {
		tr.Year, _ = strconv.Atoi(m[1])
		if m[2] != "" {
			tr.Date = m[1] + "-" + m[2] + "-" + m[3]
		}
	}
	tr.Genres = split(t.get("genre"), ",")
	c := strings.ToLower(t.get("compilation", "itunescompilation", "cpil", "tcmp"))
	tr.Compilation = c == "1" || c == "true" || c == "yes"
	tr.MBRecording = mbid(t.get("musicbrainztrackid", "musicbrainzrecordingid"))
	tr.MBRelease = mbid(t.get("musicbrainzalbumid", "musicbrainzreleaseid"))
	tr.MBReleaseGroup = mbid(t.get("musicbrainzreleasegroupid"))
	tr.MBArtist = mbid(t.get("musicbrainzartistid"))
	tr.MBAlbumArtist = mbid(t.get("musicbrainzalbumartistid"))
	return tr
}

var (
	// "1-03 Title", "03 - Title", "03. Title", "03 Title", "103 Title" is
	// track 103 only on a disc-less album, so three digits stay one number.
	discTrackRE = regexp.MustCompile(`^(\d)[-.](\d{1,3})[\s.\-_)]+(.+)$`)
	trackRE     = regexp.MustCompile(`^(\d{1,3})[\s.\-_)]+(.+)$`)
	discDirRE   = regexp.MustCompile(`(?i)^(?:cd|disc|disk)[\s._-]*(\d{1,2})(?:\b.*)?$`)
	yearDirRE   = regexp.MustCompile(`^(.*?)[\s._-]*[\(\[](\d{4})[\)\]]\s*$`)
	yearLeadRE  = regexp.MustCompile(`^(\d{4})\s*-\s*(.+)$`)
)

// FromPath reads what folder and file names say. rel is relative to the
// library folder, "/" separated.
func FromPath(rel string) Track {
	var tr Track
	dir, file := path.Split(rel)
	stem := strings.TrimSuffix(file, path.Ext(file))
	if m := discTrackRE.FindStringSubmatch(stem); m != nil {
		tr.Disc, _ = strconv.Atoi(m[1])
		tr.Number, _ = strconv.Atoi(m[2])
		stem = m[3]
	} else if m := trackRE.FindStringSubmatch(stem); m != nil {
		tr.Number, _ = strconv.Atoi(m[1])
		stem = m[2]
	}
	tr.Title = strings.TrimSpace(stem)

	var dirs []string
	for _, d := range strings.Split(strings.Trim(dir, "/"), "/") {
		if d != "" {
			dirs = append(dirs, d)
		}
	}
	if n := len(dirs); n > 0 {
		if m := discDirRE.FindStringSubmatch(dirs[n-1]); m != nil && n > 1 {
			if tr.Disc == 0 {
				tr.Disc, _ = strconv.Atoi(m[1])
			}
			dirs = dirs[:n-1]
		}
	}
	album := ""
	switch n := len(dirs); {
	case n >= 2:
		tr.AlbumArtist = strings.TrimSpace(dirs[n-2])
		album = dirs[n-1]
	case n == 1:
		album = dirs[0]
		// "Artist - Album" as one folder.
		if a, b, ok := strings.Cut(album, " - "); ok && yearLeadRE.FindStringSubmatch(album) == nil {
			tr.AlbumArtist, album = strings.TrimSpace(a), b
		}
	}
	if m := yearDirRE.FindStringSubmatch(album); m != nil {
		album = m[1]
		tr.Year, _ = strconv.Atoi(m[2])
	} else if m := yearLeadRE.FindStringSubmatch(album); m != nil {
		tr.Year, _ = strconv.Atoi(m[1])
		album = m[2]
	}
	tr.Album = strings.TrimSpace(album)
	// "Artist - Title" as the file name, when the folders gave no artist.
	if tr.AlbumArtist == "" {
		if a, b, ok := strings.Cut(tr.Title, " - "); ok {
			tr.Artists, tr.Title = []string{strings.TrimSpace(a)}, strings.TrimSpace(b)
		}
	}
	return tr
}

// Merge fills what the tags leave empty from the path.
func Merge(tags, fromPath Track) Track {
	t := tags
	if t.Title == "" {
		t.Title = fromPath.Title
	}
	if len(t.Artists) == 0 {
		t.Artists = fromPath.Artists
		if len(t.Artists) == 0 && fromPath.AlbumArtist != "" && t.AlbumArtist == "" {
			t.Artists = []string{fromPath.AlbumArtist}
		}
	}
	if t.AlbumArtist == "" && len(tags.Artists) == 0 {
		t.AlbumArtist = fromPath.AlbumArtist
	}
	if t.Album == "" {
		t.Album = fromPath.Album
	}
	if t.Number == 0 {
		t.Number = fromPath.Number
	}
	if t.Disc == 0 {
		t.Disc = fromPath.Disc
	}
	if t.Year == 0 {
		t.Year = fromPath.Year
	}
	if t.Title == "" {
		t.Title = "Track " + strconv.Itoa(t.Number)
	}
	return t
}

// AlbumArtistName is who an album is filed under: the album artist, else
// Various Artists for a compilation, else the track's main artist.
func (t Track) AlbumArtistName() string {
	switch {
	case t.AlbumArtist != "":
		return t.AlbumArtist
	case t.Compilation:
		return VariousArtists
	case len(t.Artists) > 0:
		return t.Artists[0]
	}
	return UnknownArtist
}

// AlbumName is the album, or Unknown Album.
func (t Track) AlbumName() string {
	if t.Album != "" {
		return t.Album
	}
	return UnknownAlbum
}

// AlbumArtistMBID is the MusicBrainz id of the album artist, when the tags
// say which it is.
func (t Track) AlbumArtistMBID() string {
	if t.MBAlbumArtist != "" {
		return t.MBAlbumArtist
	}
	if t.AlbumArtist == "" && !t.Compilation {
		return t.MBArtist
	}
	return ""
}

// Fold is a comparison key for names: lower case, letters and digits, so
// "AC/DC" and "ACDC" or "Beyoncé" spelled twice the same group together.
// Names with no letters or digits ("!!!") keep their characters.
func Fold(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return strings.ToLower(strings.TrimSpace(name))
	}
	return b.String()
}
