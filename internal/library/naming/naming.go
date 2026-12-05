// Package naming turns file paths into movie and episode identities. It is
// pure (no I/O) and table-tested against real-world naming styles: the
// Plex/Jellyfin conventions, scene release names, and common variations.
package naming

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// VideoExts are the file extensions scanned as video.
var VideoExts = map[string]bool{
	".mkv": true, ".mp4": true, ".m4v": true, ".avi": true, ".mov": true, ".wmv": true, ".ts": true,
	".m2ts": true, ".mts": true, ".mpg": true, ".mpeg": true, ".webm": true, ".flv": true, ".ogv": true,
	".3gp": true, ".vob": true, ".divx": true, ".asf": true,
}

// AudioExts are the file extensions scanned in music libraries.
var AudioExts = map[string]bool{
	".mp3": true, ".flac": true, ".m4a": true, ".m4b": true, ".aac": true, ".ogg": true, ".oga": true, ".opus": true,
	".wav": true, ".wma": true, ".aif": true, ".aiff": true, ".alac": true, ".ape": true, ".wv": true,
	".mka": true, ".dsf": true, ".mpc": true,
}

// IsAudio reports whether name has an audio extension.
func IsAudio(name string) bool { return AudioExts[strings.ToLower(path.Ext(name))] }

// SubtitleExts are external subtitle extensions recorded next to videos.
var SubtitleExts = map[string]bool{".srt": true, ".vtt": true, ".ass": true, ".ssa": true, ".sub": true, ".sup": true}

// IsLyrics reports whether name could be a lyrics file beside a song (.lrc or .txt).
func IsLyrics(name string) bool {
	e := strings.ToLower(path.Ext(name))
	return e == ".lrc" || e == ".txt"
}

// IsVideo reports whether name has a video extension.
func IsVideo(name string) bool { return VideoExts[strings.ToLower(path.Ext(name))] }

// IsSubtitle reports whether name has a subtitle extension.
func IsSubtitle(name string) bool { return SubtitleExts[strings.ToLower(path.Ext(name))] }

// ignoredDirs are folders never scanned: system folders, NAS metadata,
// trash, and extras (handled in a later phase).
var ignoredDirs = map[string]bool{
	"@eadir": true, "#recycle": true, "$recycle.bin": true, "system volume information": true,
	".trash": true, ".trashes": true, "lost+found": true, ".deletedbytmm": true, ".actors": true,
	"extras": true, "featurettes": true, "behind the scenes": true, "deleted scenes": true,
	"interviews": true, "scenes": true, "shorts": true, "trailers": true, "other": true, "samples": true,
	"sample": true, "bonus": true, "clips": true, "trailer": true, "teasers": true, "featurette": true,
	"extra": true, "backdrops": true, "theme-music": true,
}

// Extras named the Plex, Jellyfin and Kodi way, next to the main file or as
// the whole name: "Movie-trailer.mkv", "tvshow-trailer.mp4", "trailer.mp4",
// "Movie.teaser2.mkv", "Movie-behindthescenes.mkv", "theme.mp4". Words that
// could end a real title or a scene-style episode name ("The Big Short",
// "Show.S01E05.The.Other") count only after "-" or "_"; "trailer" and the
// like also after "." or a space.
var (
	extraClearRE = regexp.MustCompile(`(?i)[-._ ](trailer|teaser|featurette|behindthescenes|deletedscene|themevideo)[-._ ]?\(?\d{0,2}\)?$`)
	extraPlexRE  = regexp.MustCompile(`(?i)[-_](deleted|interview|scene|clip|short|other|extra|theme)[-_ ]?\(?\d{0,2}\)?$`)
	extraWholeRE = regexp.MustCompile(`(?i)^(trailer|teaser|theme|backdrop|featurette)[-._ ]?\(?\d{0,2}\)?$`)
)

// IsExtra reports whether a video file is an extra (a trailer, teaser,
// featurette, deleted scene, theme video …) rather than a film or episode.
func IsExtra(name string) bool {
	stem := strings.TrimSuffix(name, path.Ext(name))
	stem = strings.TrimSpace(bracketTagRE.ReplaceAllString(stem, " ")) // "[1080p]" after the word
	return extraClearRE.MatchString(stem) || extraPlexRE.MatchString(stem) || extraWholeRE.MatchString(stem)
}

// SystemDir reports whether a folder is a system, NAS or trash folder (as
// opposed to extras, which music libraries keep).
func SystemDir(name string) bool {
	switch strings.ToLower(name) {
	case "@eadir", "#recycle", "$recycle.bin", "system volume information", "lost+found":
		return true
	}
	return strings.HasPrefix(name, ".")
}

// IgnoredDir reports whether a folder should be skipped.
func IgnoredDir(name string) bool {
	return strings.HasPrefix(name, ".") || ignoredDirs[strings.ToLower(name)]
}

var sampleRE = regexp.MustCompile(`(?i)(^|[ ._\-\[\(])sample([ ._\-\]\)]|$)`)

// IsSample reports whether a file looks like a release sample clip.
func IsSample(name string) bool {
	return sampleRE.MatchString(strings.TrimSuffix(name, path.Ext(name)))
}

// ── shared cleaning ──────────────────────────────────────────────────────

var (
	// Tokens that end a title in release names.
	releaseTokenRE = regexp.MustCompile(`(?i)(^|[ \[\(])(2160p|1080[pi]|720p|576p|480p|4k|uhd|hdr10\+?|hdr|dv|dolby[ .]?vision|` +
		`blu-?ray|bdrip|brrip|bdremux|remux|web-?dl|web-?rip|webrip|web|hdtv|pdtv|dvdrip|dvd|hdrip|` +
		`x26[45]|h\.?26[45]|hevc|avc|xvid|divx|10bit|8bit|aac|ac3|eac3|dts|truehd|atmos|ddp?5\.1|` +
		`proper|repack|internal|limited|multi|dubbed|subbed|nf|amzn|dsnp|hmax|atvp)([ \]\)\-]|$)`)
	bracketTagRE = regexp.MustCompile(`\s*\[[^\]]*\]\s*`)
	idTagRE      = regexp.MustCompile(`(?i)\s*[\[\{](?:tmdb|tvdb|imdb)(?:id)?[-=][^\]\}]*[\]\}]\s*`)
	editionTagRE = regexp.MustCompile(`(?i)\{edition-([^}]+)\}`)
	editionRE    = regexp.MustCompile(`(?i)\b(director'?s[ .]cut|extended(?:[ .](?:edition|cut))?|unrated|uncut|` +
		`theatrical(?:[ .]cut)?|remastered|imax(?:[ .]edition)?|ultimate[ .](?:edition|cut)|special[ .]edition|` +
		`final[ .]cut|criterion)\b`)
	resolutionRE = regexp.MustCompile(`(?i)\b(2160p|1080[pi]|720p|576p|480p|4k|uhd)\b`)
	spacesRE     = regexp.MustCompile(`\s+`)
)

// dotsToSpaces converts scene-style "Name.Of.Movie" to "Name Of Movie".
func dotsToSpaces(s string) string {
	s = strings.ReplaceAll(s, "_", " ")
	if strings.Count(s, ".") >= 2 && !strings.Contains(s, " ") || strings.Count(s, ".") >= 3 {
		// Keep dots inside acronyms like "S.W.A.T." intact as letters.
		s = strings.ReplaceAll(s, ".", " ")
	}
	return s
}

func tidy(s string) string {
	s = spacesRE.ReplaceAllString(s, " ")
	return strings.Trim(s, " -_.([{,")
}

// cutRelease removes everything from the first release token on, but never
// the whole string (a title must remain).
func cutRelease(s string) string {
	if loc := releaseTokenRE.FindStringIndex(s); loc != nil && loc[0] > 0 {
		s = s[:loc[0]]
	}
	return s
}

// cutReleaseAll removes everything from the first release token on, even if
// that leaves nothing (episode titles are optional).
func cutReleaseAll(s string) string {
	if loc := releaseTokenRE.FindStringIndex(s); loc != nil {
		s = s[:loc[0]]
	}
	return s
}

// findYear returns the last plausible release year in s that is not at the
// very start (so "1917" and "2001 A Space Odyssey" keep their numbers as
// titles). Years far in the future ("Blade Runner 2049") are title words.
func findYear(s string) (year int, start, end int, ok bool) {
	maxYear := time.Now().Year() + 2
	isDelim := func(i int) bool {
		if i < 0 || i >= len(s) {
			return true
		}
		return strings.ContainsRune(" ()[].-_,", rune(s[i]))
	}
	for i := len(s) - 4; i > 0; i-- {
		if !isDelim(i-1) || !isDelim(i+4) {
			continue
		}
		y, err := strconv.Atoi(s[i : i+4])
		if err != nil || y < 1900 || y > maxYear {
			continue
		}
		return y, i, i + 4, true
	}
	return 0, 0, 0, false
}

// SortTitle returns a lower-case sort key without a leading article.
func SortTitle(title string) string {
	t := strings.ToLower(strings.TrimSpace(title))
	t = strings.TrimLeftFunc(t, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, a := range []string{"the ", "a ", "an "} {
		if strings.HasPrefix(t, a) && len(t) > len(a) {
			return t[len(a):]
		}
	}
	return t
}

// Normalize returns a key for comparing titles: lower case, letters and
// digits only, single spaces.
func Normalize(title string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(title) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		case r == '\'' || r == '’':
			// "Ocean's" and "Oceans" compare equal.
		default:
			space = true
		}
	}
	return b.String()
}

func editionName(raw string) string {
	r := strings.ToLower(strings.ReplaceAll(raw, ".", " "))
	switch {
	case strings.HasPrefix(r, "director"):
		return "Director's Cut"
	case strings.HasPrefix(r, "extended"):
		return "Extended"
	case r == "unrated" || r == "uncut":
		return "Unrated"
	case strings.HasPrefix(r, "theatrical"):
		return "Theatrical"
	case r == "remastered":
		return "Remastered"
	case strings.HasPrefix(r, "imax"):
		return "IMAX"
	case strings.HasPrefix(r, "ultimate"):
		return "Ultimate"
	case strings.HasPrefix(r, "special"):
		return "Special Edition"
	case strings.HasPrefix(r, "final"):
		return "Final Cut"
	case r == "criterion":
		return "Criterion"
	}
	return strings.TrimSpace(raw)
}

func quality(s string) string {
	m := resolutionRE.FindString(s)
	switch strings.ToLower(m) {
	case "4k", "uhd":
		return "2160p"
	case "1080i":
		return "1080p"
	}
	return strings.ToLower(m)
}

// ── movies ───────────────────────────────────────────────────────────────

// Movie is what a movie file name says.
type Movie struct {
	Title   string
	Year    int // 0 when unknown
	Edition string
	Part    int    // 1, 2 … for split files; 0 when not split
	Quality string // "2160p", "1080p" … from the name, if present
}

var partRE = regexp.MustCompile(`(?i)[ ._\-]*[\(\[]?(?:cd|disc|disk|dvd|part|pt)[ ._\-]?([1-9][0-9]?)[\)\]]?$`)

// parseMovieName parses one name (a file stem or a folder name).
func parseMovieName(name string) (title string, year int, rest string) {
	name = idTagRE.ReplaceAllString(name, " ")
	s := dotsToSpaces(name)
	if y, start, end, ok := findYear(s); ok {
		title, year, rest = s[:start], y, s[end:]
	} else {
		title = cutRelease(s)
		rest = s[len(title):]
	}
	title = bracketTagRE.ReplaceAllString(title, " ")
	title = editionRE.ReplaceAllString(title, " ")
	return tidy(title), year, rest
}

// ParseMovie parses a path relative to the library root ("/" separators).
func ParseMovie(rel string) (Movie, bool) {
	rel = path.Clean("/" + strings.ReplaceAll(rel, "\\", "/"))[1:]
	file := path.Base(rel)
	stem := strings.TrimSuffix(file, path.Ext(file))
	var m Movie

	if e := editionTagRE.FindStringSubmatch(stem); e != nil {
		m.Edition = strings.TrimSpace(e[1])
		stem = editionTagRE.ReplaceAllString(stem, " ")
	}
	if p := partRE.FindStringSubmatch(stem); p != nil {
		m.Part, _ = strconv.Atoi(p[1])
		stem = stem[:len(stem)-len(p[0])]
	}

	title, year, rest := parseMovieName(stem)
	dir := path.Dir(rel)
	if dir != "." {
		// The folder wins when the file name has no year but the folder has
		// one, or when the file name is generic ("movie.mkv", "VTS_01_1").
		ft, fy, frest := parseMovieName(path.Base(dir))
		if fy != 0 && (year == 0 || title == "") || title == "" {
			title, year = ft, fy
			if m.Edition == "" {
				if e := editionRE.FindString(path.Base(dir)); e != "" {
					m.Edition = editionName(e)
				}
			}
			rest += " " + frest
		}
	}
	if title == "" {
		return Movie{}, false
	}
	if m.Edition == "" {
		if e := editionRE.FindString(rest); e != "" {
			m.Edition = editionName(e)
		}
	}
	m.Title, m.Year, m.Quality = title, year, quality(rest+" "+stem)
	return m, true
}

// ── episodes ─────────────────────────────────────────────────────────────

// Episode is what an episode file path says.
type Episode struct {
	ShowTitle  string
	ShowYear   int
	Season     int
	Episode    int // 0 for date-based episodes
	EpisodeEnd int // last episode of a multi-episode file, else 0
	Title      string
	AirDate    string // YYYY-MM-DD for date-based episodes
	Absolute   bool   // numbered without a season (anime style)
}

var (
	sxxexxRE    = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])s(\d{1,4})[ ._\-]*e(\d{1,4})`)
	moreEpRE    = regexp.MustCompile(`(?i)^(?:[ ._]?-?[ ._]?e|-)(\d{1,4})`)
	nxnnRE      = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(\d{1,2})x(\d{2,3})(?:[^0-9]|$)`)
	dateRE      = regexp.MustCompile(`(?:^|[^0-9])((?:19|20)\d{2})[.\-_ ](\d{2})[.\-_ ](\d{2})(?:[^0-9]|$)`)
	seasonDirRE = regexp.MustCompile(`(?i)^(?:season|series|staffel|saison|temporada|séria|seria|s)[ ._\-]*(\d{1,4})$`)
	specialsRE  = regexp.MustCompile(`(?i)^(specials?|extras? season)$`)
	bareEpRE    = regexp.MustCompile(`(?i)^(?:e|ep|episode)?[ ._\-]*(\d{1,3})(?:[^0-9]|$)`)
	absoluteRE  = regexp.MustCompile(`(?:^|\s)-\s(\d{2,4})(?:v\d)?(?:\s|$|\[|\()`)
	// Anime: a season in the title before the episode number, as fansub
	// releases write it ("Title S2 - 05", "Title Season 2 - 05", "Title 2nd Season - 05").
	animeSeasonRE = regexp.MustCompile(`(?i)(?:^|\s)(?:s(\d{1,2})|season\s*(\d{1,2})|(\d{1,2})(?:st|nd|rd|th)\s+season)\s+-\s+(\d{1,4})(?:v\d)?(?:\s|$|\[|\()`)
	// A fansub release starts with the group in brackets: "[Group] Title - 01".
	fansubRE = regexp.MustCompile(`^\[[^\]]+\]`)
)

// dropVersion removes a release version ("v2") right after an episode number.
func dropVersion(rest string) string {
	if len(rest) >= 2 && (rest[0] == 'v' || rest[0] == 'V') && rest[1] >= '0' && rest[1] <= '9' {
		return rest[2:]
	}
	return rest
}

// yearLike reports whether a number after " - " is a year ("Akira - 1988"),
// not an episode.
func yearLike(n string) bool {
	y, _ := strconv.Atoi(n)
	return len(n) == 4 && y >= 1900 && y <= time.Now().Year()+2
}

// IsSeasonDir reports whether a folder name is a season's ("Season 1",
// "S01", "Specials").
func IsSeasonDir(name string) bool {
	_, ok := seasonFromDir(name)
	return ok
}

// seasonFromDir returns the season a folder name stands for.
func seasonFromDir(name string) (int, bool) {
	name = strings.TrimSpace(name)
	if specialsRE.MatchString(name) {
		return 0, true
	}
	if m := seasonDirRE.FindStringSubmatch(name); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n, true
	}
	return 0, false
}

func showFromFolder(name string) (string, int) {
	name = idTagRE.ReplaceAllString(name, " ")
	s := dotsToSpaces(name)
	if y, start, end, ok := findYear(s); ok && strings.TrimSpace(strings.Trim(s[end:], ")] ")) == "" {
		return tidy(s[:start]), y
	}
	return tidy(bracketTagRE.ReplaceAllString(s, " ")), 0
}

func episodeTitle(rest string) string {
	rest = cutReleaseAll(rest)
	rest = bracketTagRE.ReplaceAllString(rest, " ")
	return tidy(rest)
}

// ParseEpisode parses a path relative to a show library's root.
func ParseEpisode(rel string) (Episode, bool) {
	rel = path.Clean("/" + strings.ReplaceAll(rel, "\\", "/"))[1:]
	parts := strings.Split(rel, "/")
	file := parts[len(parts)-1]
	dirs := parts[:len(parts)-1]
	stem := dotsToSpaces(strings.TrimSuffix(file, path.Ext(file)))

	var e Episode
	seasonFromFolder, haveFolderSeason := -1, false
	if len(dirs) > 0 {
		e.ShowTitle, e.ShowYear = showFromFolder(dirs[0])
		if len(dirs) > 1 {
			if n, ok := seasonFromDir(dirs[len(dirs)-1]); ok {
				seasonFromFolder, haveFolderSeason = n, true
			}
		}
	}

	var prefix, rest string
	switch {
	case sxxexxRE.MatchString(stem):
		m := sxxexxRE.FindStringSubmatchIndex(stem)
		e.Season, _ = strconv.Atoi(stem[m[2]:m[3]])
		e.Episode, _ = strconv.Atoi(stem[m[4]:m[5]])
		prefix, rest = stem[:m[0]], stem[m[1]:]
		for {
			mm := moreEpRE.FindStringSubmatch(rest)
			if mm == nil {
				break
			}
			n, _ := strconv.Atoi(mm[1])
			if n <= e.Episode || n > e.Episode+20 {
				break
			}
			e.EpisodeEnd = n
			rest = rest[len(mm[0]):]
		}
	case nxnnRE.MatchString(stem):
		m := nxnnRE.FindStringSubmatchIndex(stem)
		e.Season, _ = strconv.Atoi(stem[m[2]:m[3]])
		e.Episode, _ = strconv.Atoi(stem[m[4]:m[5]])
		prefix, rest = stem[:m[2]], stem[m[5]:]
	case dateRE.MatchString(stem):
		m := dateRE.FindStringSubmatchIndex(stem)
		y, mo, d := stem[m[2]:m[3]], stem[m[4]:m[5]], stem[m[6]:m[7]]
		e.AirDate = y + "-" + mo + "-" + d
		e.Season, _ = strconv.Atoi(y)
		prefix, rest = stem[:m[2]], stem[m[7]:]
	case haveFolderSeason && bareEpRE.MatchString(stem):
		m := bareEpRE.FindStringSubmatchIndex(stem)
		e.Season = seasonFromFolder
		e.Episode, _ = strconv.Atoi(stem[m[2]:m[3]])
		rest = stem[m[3]:]
	case (len(dirs) > 0 || fansubRE.MatchString(stem)) && animeSeasonRE.MatchString(stem):
		m := animeSeasonRE.FindStringSubmatchIndex(stem)
		for g := 2; g <= 6; g += 2 { // whichever way the season was written
			if m[g] >= 0 {
				e.Season, _ = strconv.Atoi(stem[m[g]:m[g+1]])
				break
			}
		}
		e.Episode, _ = strconv.Atoi(stem[m[8]:m[9]])
		prefix, rest = stem[:m[0]], dropVersion(stem[m[9]:])
	case (len(dirs) > 0 || fansubRE.MatchString(stem)) && absoluteRE.MatchString(stem) && !yearLike(absoluteRE.FindStringSubmatch(stem)[1]):
		m := absoluteRE.FindStringSubmatchIndex(stem)
		e.Season, e.Absolute = 1, true
		e.Episode, _ = strconv.Atoi(stem[m[2]:m[3]])
		prefix, rest = stem[:m[0]], dropVersion(stem[m[3]:])
	default:
		return Episode{}, false
	}
	if haveFolderSeason && e.AirDate == "" {
		// An explicit season folder overrides a conflicting number only for
		// specials, which are often named S00 inconsistently.
		if seasonFromFolder == 0 {
			e.Season = 0
		}
	}
	if e.ShowTitle == "" {
		e.ShowTitle, e.ShowYear = showFromFolder(cutRelease(prefix))
	}
	if e.ShowTitle == "" {
		return Episode{}, false
	}
	e.Title = episodeTitle(rest)
	return e, true
}

// ── subtitles ────────────────────────────────────────────────────────────

// Subtitle describes an external subtitle file next to a video.
type Subtitle struct {
	Language string // as written in the name ("en", "slk", "English"), may be empty
	Forced   bool
	SDH      bool
	Default  bool
}

// MatchSubtitle reports whether subName belongs to the video with stem
// videoStem, and what its name says about it ("Movie.en.forced.srt").
func MatchSubtitle(videoStem, subName string) (Subtitle, bool) {
	subStem := strings.TrimSuffix(subName, path.Ext(subName))
	if !strings.HasPrefix(strings.ToLower(subStem), strings.ToLower(videoStem)) {
		return Subtitle{}, false
	}
	tail := subStem[len(videoStem):]
	if tail != "" && tail[0] != '.' && tail[0] != '_' && tail[0] != ' ' && tail[0] != '-' {
		return Subtitle{}, false // "Movie 2.srt" is not a subtitle of "Movie"
	}
	var s Subtitle
	for _, tok := range strings.FieldsFunc(tail, func(r rune) bool { return r == '.' || r == '_' || r == ' ' || r == '-' }) {
		switch strings.ToLower(tok) {
		case "forced", "foreign":
			s.Forced = true
		case "sdh", "hi", "cc":
			s.SDH = true
		case "default":
			s.Default = true
		default:
			if s.Language == "" && len(tok) >= 2 && len(tok) <= 12 && isLetters(tok) {
				s.Language = tok
			}
		}
	}
	return s, true
}

func isLetters(s string) bool {
	for _, r := range s {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

// ── search ───────────────────────────────────────────────────────────────

// Fold returns text lower-cased with accents removed ("Amélie" → "amelie"),
// keeping only letters and digits separated by single spaces.
func Fold(s string) string {
	decomposed := norm.NFD.String(s)
	var b strings.Builder
	space := false
	for _, r := range decomposed {
		switch {
		case unicode.Is(unicode.Mn, r):
			// combining accent: drop
		case r == 'ß':
			b.WriteString("ss")
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(unicode.ToLower(r))
		case r == '\'' || r == '’':
		default:
			space = true
		}
	}
	return foldSpecial.Replace(b.String())
}

// Letters that do not decompose into a base letter plus accent.
var foldSpecial = strings.NewReplacer("ø", "o", "æ", "ae", "œ", "oe", "ł", "l", "đ", "d", "ı", "i")

// SearchText builds the stored search text for an item from its titles.
func SearchText(titles ...string) string {
	seen := map[string]bool{}
	var parts []string
	for _, t := range titles {
		f := Fold(t)
		if f != "" && !seen[f] {
			seen[f] = true
			parts = append(parts, f)
		}
	}
	return strings.Join(parts, " ")
}
