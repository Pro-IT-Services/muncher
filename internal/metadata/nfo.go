package metadata

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"muncher/internal/ratings"
)

// NFO files are the Kodi format, also written by Jellyfin, Emby and
// tinyMediaManager. Go's XML decoder does not expand external entities, so
// untrusted files are safe to read.

const maxNFOBytes = 2 << 20

type nfoRating struct {
	Name    string  `xml:"name,attr"`
	Default bool    `xml:"default,attr"`
	Value   float64 `xml:"value"`
}

type nfoActor struct {
	Name  string `xml:"name"`
	Role  string `xml:"role"`
	Order int    `xml:"order"`
	Thumb string `xml:"thumb"`
	TMDb  string `xml:"tmdbid"`
}

type nfoUniqueID struct {
	Type  string `xml:"type,attr"`
	Value string `xml:",chardata"`
}

type nfoSet struct {
	Name     string `xml:"name"`
	Overview string `xml:"overview"`
	Plain    string `xml:",chardata"`
	TMDb     string `xml:"tmdbcolid,attr"`
}

// nfoDoc covers <movie>, <tvshow> and <episodedetails>.
type nfoDoc struct {
	XMLName       xml.Name
	Title         string        `xml:"title"`
	OriginalTitle string        `xml:"originaltitle"`
	SortTitle     string        `xml:"sorttitle"`
	ShowTitle     string        `xml:"showtitle"`
	Year          string        `xml:"year"`
	Premiered     string        `xml:"premiered"`
	ReleaseDate   string        `xml:"releasedate"`
	Aired         string        `xml:"aired"`
	Plot          string        `xml:"plot"`
	Outline       string        `xml:"outline"`
	Tagline       string        `xml:"tagline"`
	Runtime       string        `xml:"runtime"`
	MPAA          string        `xml:"mpaa"`
	Certification string        `xml:"certification"`
	Rating        string        `xml:"rating"`
	Ratings       []nfoRating   `xml:"ratings>rating"`
	Genres        []string      `xml:"genre"`
	Studios       []string      `xml:"studio"`
	Countries     []string      `xml:"country"`
	Directors     []string      `xml:"director"`
	Writers       []string      `xml:"credits"`
	Actors        []nfoActor    `xml:"actor"`
	Set           *nfoSet       `xml:"set"`
	UniqueIDs     []nfoUniqueID `xml:"uniqueid"`
	ID            string        `xml:"id"`
	IMDbID        string        `xml:"imdbid"`
	TMDbID        string        `xml:"tmdbid"`
	TVDBID        string        `xml:"tvdbid"`
	Status        string        `xml:"status"`
	Season        string        `xml:"season"`
	Episode       string        `xml:"episode"`
}

var (
	imdbRE     = regexp.MustCompile(`\btt\d{7,9}\b`)
	tmdbURLRE  = regexp.MustCompile(`themoviedb\.org/(movie|tv)/(\d+)`)
	digitsOnly = regexp.MustCompile(`^\d+$`)
)

// NFO is what an .nfo file says. Meta may be nil for a "URL only" file that
// carries just an IMDb or TMDb link.
type NFO struct {
	Kind    string // movie, tvshow, episodedetails, url
	Meta    *ItemMeta
	Episode *EpisodeMeta // for episodedetails
}

// ReadNFO parses an .nfo file. It returns (nil, nil) when the file does not exist.
func ReadNFO(path string) (*NFO, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxNFOBytes))
	if err != nil {
		return nil, err
	}
	return ParseNFO(data)
}

// ParseNFO parses .nfo content.
func ParseNFO(data []byte) (*NFO, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	trimmed := bytes.TrimSpace(data)
	start := bytes.IndexByte(trimmed, '<')
	if start < 0 {
		return urlNFO(trimmed), nil
	}
	var doc nfoDoc
	dec := xml.NewDecoder(bytes.NewReader(trimmed[start:]))
	dec.Strict = false
	dec.CharsetReader = func(charset string, input io.Reader) (io.Reader, error) { return input, nil }
	if err := dec.Decode(&doc); err != nil {
		// Some tools append a URL after the XML; others write broken XML.
		if n := urlNFO(trimmed); n.Meta != nil {
			return n, nil
		}
		return nil, err
	}
	out := &NFO{Kind: doc.XMLName.Local}
	m := &ItemMeta{
		IDs:           map[string]string{},
		Title:         strings.TrimSpace(doc.Title),
		OriginalTitle: strings.TrimSpace(doc.OriginalTitle),
		SortTitle:     strings.TrimSpace(doc.SortTitle),
		Overview:      strings.TrimSpace(firstNonEmpty(doc.Plot, doc.Outline)),
		Tagline:       strings.TrimSpace(doc.Tagline),
		ReleaseDate:   dateOnly(firstNonEmpty(doc.Premiered, doc.ReleaseDate, doc.Aired)),
		Genres:        cleanList(doc.Genres),
		Studios:       cleanList(doc.Studios),
		Countries:     cleanList(doc.Countries),
		ContentRating: contentRating(firstNonEmpty(doc.MPAA, doc.Certification)),
		Status:        strings.TrimSpace(doc.Status),
	}
	m.Year, _ = strconv.Atoi(strings.TrimSpace(doc.Year))
	if m.Year == 0 {
		m.Year = yearOf(m.ReleaseDate)
	}
	m.RuntimeMin, _ = strconv.Atoi(strings.TrimSpace(doc.Runtime))
	m.Rating = nfoRatingValue(doc)
	for _, u := range doc.UniqueIDs {
		t, v := strings.ToLower(strings.TrimSpace(u.Type)), strings.TrimSpace(u.Value)
		if v != "" && (t == "tmdb" || t == "imdb" || t == "tvdb") {
			m.IDs[t] = v
		}
	}
	setID := func(k, v string) {
		if v = strings.TrimSpace(v); v != "" && m.IDs[k] == "" {
			m.IDs[k] = v
		}
	}
	setID("imdb", doc.IMDbID)
	setID("tmdb", doc.TMDbID)
	setID("tvdb", doc.TVDBID)
	if id := strings.TrimSpace(doc.ID); id != "" {
		switch {
		case imdbRE.MatchString(id):
			setID("imdb", id)
		case digitsOnly.MatchString(id) && out.Kind == "movie":
			setID("tmdb", id)
		case digitsOnly.MatchString(id) && out.Kind == "tvshow":
			setID("tvdb", id) // older Kodi scrapers stored the TVDB id here
		}
	}
	for _, d := range cleanList(doc.Directors) {
		m.Credits = append(m.Credits, PersonCredit{Name: d, Role: "director", Order: len(m.Credits)})
	}
	for _, w := range cleanList(doc.Writers) {
		m.Credits = append(m.Credits, PersonCredit{Name: w, Role: "writer", Order: len(m.Credits)})
	}
	for i, a := range doc.Actors {
		name := strings.TrimSpace(a.Name)
		if name == "" {
			continue
		}
		order := a.Order
		if order == 0 {
			order = i
		}
		m.Credits = append(m.Credits, PersonCredit{Name: name, Role: "actor", Character: strings.TrimSpace(a.Role),
			Order: order, TmdbID: strings.TrimSpace(a.TMDb)})
	}
	if doc.Set != nil {
		name := strings.TrimSpace(firstNonEmpty(doc.Set.Name, doc.Set.Plain))
		if name != "" {
			m.Collection = &CollectionMeta{Name: name, Overview: strings.TrimSpace(doc.Set.Overview), TmdbID: doc.Set.TMDb}
		}
	}
	if out.Kind == "episodedetails" {
		e := &EpisodeMeta{Title: m.Title, Overview: m.Overview, AirDate: m.ReleaseDate, RuntimeMin: m.RuntimeMin, Rating: m.Rating}
		e.Season, _ = strconv.Atoi(strings.TrimSpace(doc.Season))
		e.Episode, _ = strconv.Atoi(strings.TrimSpace(doc.Episode))
		for _, c := range m.Credits {
			if c.Role == "actor" {
				c.Role = "guest"
			}
			e.Credits = append(e.Credits, c)
		}
		out.Episode = e
	}
	out.Meta = m
	return out, nil
}

// urlNFO handles files that contain only a link to IMDb or TMDb.
func urlNFO(data []byte) *NFO {
	n := &NFO{Kind: "url"}
	ids := map[string]string{}
	if m := imdbRE.Find(data); m != nil {
		ids["imdb"] = string(m)
	}
	if m := tmdbURLRE.FindSubmatch(data); m != nil {
		ids["tmdb"] = string(m[2])
	}
	if len(ids) > 0 {
		n.Meta = &ItemMeta{IDs: ids}
	}
	return n
}

func nfoRatingValue(doc nfoDoc) float64 {
	var best float64
	for _, r := range doc.Ratings {
		if r.Default && r.Value > 0 {
			return r.Value
		}
		if best == 0 && r.Value > 0 {
			best = r.Value
		}
	}
	if best == 0 {
		best, _ = strconv.ParseFloat(strings.TrimSpace(doc.Rating), 64)
	}
	if best > 10 {
		best = 0
	}
	return best
}

// contentRating turns "Rated PG-13" or "US:PG-13" into "PG-13"; a label
// whose meaning depends on the country keeps it ("MX:C").
func contentRating(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, ":"); i >= 0 && i < len(s)-1 {
		if l := strings.TrimSpace(s[i+1:]); ratings.Ambiguous(l) && i == 2 {
			return strings.ToUpper(s[:2]) + ":" + l
		}
		s = s[i+1:]
	}
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "Rated "))
}

func dateOnly(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
		return s[:10]
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// cleanList trims entries, splits "A / B" lists and drops duplicates.
func cleanList(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range in {
		for _, part := range strings.Split(v, " / ") {
			part = strings.TrimSpace(part)
			if part != "" && !seen[strings.ToLower(part)] {
				seen[strings.ToLower(part)] = true
				out = append(out, part)
			}
		}
	}
	return out
}
