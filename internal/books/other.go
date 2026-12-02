package books

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Formats Muncher reads, by file extension.
var Formats = map[string]string{".epub": "epub", ".pdf": "pdf", ".cbz": "cbz", ".cbr": "cbr"}

// Format is a book file's format ("" for other files).
func Format(name string) string { return Formats[strings.ToLower(path.Ext(name))] }

// ── comics ───────────────────────────────────────────────────────────────

// Comic is an opened comic archive: its pages in reading order.
type Comic struct {
	Meta
	Pages []string // image entries inside the archive
}

// natLess compares names the way people number pages: "2" before "10".
func natLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for a != "" && b != "" {
		ra, rb := rune(a[0]), rune(b[0])
		if unicode.IsDigit(ra) && unicode.IsDigit(rb) {
			na, ia := leadingNumber(a)
			nb, ib := leadingNumber(b)
			if na != nb {
				return na < nb
			}
			a, b = a[ia:], b[ib:]
			continue
		}
		if ra != rb {
			return ra < rb
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func leadingNumber(s string) (int, int) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' && i < 9 {
		i++
	}
	n, _ := strconv.Atoi(s[:i])
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return n, i
}

// SortNatural sorts names as people number them.
func SortNatural(list []string) {
	sort.SliceStable(list, func(i, j int) bool { return natLess(list[i], list[j]) })
}

// OpenComic lists a CBZ's pages and reads its ComicInfo.xml.
func OpenComic(z *zip.Reader) (*Comic, error) {
	c := &Comic{}
	for _, f := range z.File {
		if f.FileInfo().IsDir() || strings.HasPrefix(path.Base(f.Name), ".") || strings.Contains(f.Name, "__MACOSX") {
			continue
		}
		if isImage(f.Name) {
			c.Pages = append(c.Pages, f.Name)
		}
		if strings.EqualFold(path.Base(f.Name), "ComicInfo.xml") {
			if b, err := ReadEntry(f, 1<<20); err == nil {
				c.Meta = parseComicInfo(b)
			}
		}
	}
	if len(c.Pages) == 0 {
		return nil, ErrNotBook
	}
	SortNatural(c.Pages)
	return c, nil
}

func parseComicInfo(b []byte) Meta {
	var ci struct {
		Title, Series, Number, Summary, Writer, Penciller, Publisher, Genre, LanguageISO string
		Year, Month, Day                                                                 int
	}
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = false
	if dec.Decode(&ci) != nil {
		return Meta{}
	}
	m := Meta{Title: clean(ci.Title), Series: clean(ci.Series), Description: cleanHTML(ci.Summary),
		Publisher: clean(ci.Publisher), Language: strings.ToLower(clean(ci.LanguageISO))}
	m.SeriesIndex, _ = strconv.ParseFloat(strings.TrimSpace(ci.Number), 64)
	for _, list := range []string{ci.Writer, ci.Penciller} {
		for _, n := range strings.Split(list, ",") {
			m.Authors = appendName(m.Authors, n)
		}
	}
	for _, g := range strings.Split(ci.Genre, ",") {
		m.Subjects = appendName(m.Subjects, g)
	}
	if ci.Year > 0 {
		m.Date = strconv.Itoa(ci.Year)
		if ci.Month > 0 && ci.Day > 0 {
			m.Date += "-" + pad(ci.Month) + "-" + pad(ci.Day)
		}
	}
	if m.Title == "" && m.Series != "" {
		m.Title = m.Series
		if ci.Number != "" {
			m.Title += " " + strings.TrimSpace(ci.Number)
		}
	}
	return m
}

func pad(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// ── PDF ──────────────────────────────────────────────────────────────────

var pdfFieldRE = regexp.MustCompile(`/(Title|Author|Subject)\s*\(((?:[^()\\]|\\.|\([^()]*\))*)\)`)

// PDFMeta reads the title and author from a PDF's document information
// (the first and last 256 KiB, where it is kept; compressed object
// streams are not read).
func PDFMeta(file string) Meta {
	f, err := os.Open(file)
	if err != nil {
		return Meta{}
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Meta{}
	}
	const span = 256 << 10
	head := make([]byte, min(span, st.Size()))
	n, _ := io.ReadFull(f, head)
	buf := head[:n]
	if st.Size() > span {
		tail := make([]byte, span)
		if m, err := f.ReadAt(tail, max(st.Size()-span, span)); err == nil || err == io.EOF {
			buf = append(buf, tail[:m]...)
		}
	}
	if !bytes.HasPrefix(buf, []byte("%PDF")) {
		return Meta{}
	}
	var m Meta
	for _, mt := range pdfFieldRE.FindAllSubmatch(buf, -1) {
		v := pdfString(mt[2])
		switch string(mt[1]) {
		case "Title":
			if m.Title == "" {
				m.Title = v
			}
		case "Author":
			if len(m.Authors) == 0 {
				for _, a := range strings.Split(v, ";") {
					m.Authors = appendName(m.Authors, a)
				}
			}
		}
	}
	return m
}

// pdfString decodes a PDF literal string: escapes, and UTF-16 with a BOM.
func pdfString(raw []byte) string {
	var b []byte
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c != '\\' || i+1 >= len(raw) {
			b = append(b, c)
			continue
		}
		i++
		switch raw[i] {
		case 'n':
			b = append(b, '\n')
		case 'r', 't':
			b = append(b, ' ')
		case '0', '1', '2', '3', '4', '5', '6', '7':
			j := i
			for j < len(raw) && j < i+3 && raw[j] >= '0' && raw[j] <= '7' {
				j++
			}
			n, _ := strconv.ParseUint(string(raw[i:j]), 8, 8)
			b = append(b, byte(n))
			i = j - 1
		default:
			b = append(b, raw[i])
		}
	}
	if len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF {
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
		}
		return clean(string(utf16.Decode(u)))
	}
	// PDFDocEncoding is Latin-1 for the printable range.
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return clean(string(r))
}

// ── audiobooks ───────────────────────────────────────────────────────────

func tagKey(k string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(k) {
		if r != ' ' && r != '_' && r != '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func splitNames(v string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(v, func(r rune) bool { return r == ';' || r == 0 }) {
		out = appendName(out, p)
	}
	return out
}

// AudioMeta reads an audiobook file's tags (as ffprobe reports them). The
// album is the book; a file's own title is its chapter or part.
func AudioMeta(raw map[string]string) (m Meta, part string) {
	t := map[string]string{}
	for k, v := range raw {
		t[tagKey(k)] = strings.TrimSpace(v)
	}
	get := func(keys ...string) string {
		for _, k := range keys {
			if v := t[k]; v != "" {
				return v
			}
		}
		return ""
	}
	m.Title = clean(get("album", "title"))
	part = clean(get("title"))
	m.Authors = splitNames(get("albumartist", "author", "artist", "writer"))
	m.Narrators = splitNames(get("narrator", "narratedby", "composer", "performer"))
	m.Description = cleanHTML(get("description", "desc", "longdescription", "comment", "synopsis"))
	m.Publisher = clean(get("publisher", "label"))
	if d := get("date", "year", "originaldate", "releasedate"); len(d) >= 4 {
		m.Date = dateOnly(d)
	}
	m.Subjects = splitNames(get("genre"))
	m.Series = clean(get("series", "mvnm", "movementname", "grouping"))
	m.SeriesIndex, _ = strconv.ParseFloat(strings.TrimSpace(get("seriespart", "seriesindex", "mvin", "movement")), 64)
	if isbn := isbnRE.FindString(strings.ReplaceAll(get("isbn"), "-", "")); isbn != "" {
		m.ISBN = isbn
	}
	m.Language = strings.ToLower(get("language", "lang"))
	return m, part
}

// ── folder and file names ────────────────────────────────────────────────

var (
	calibreDirRE = regexp.MustCompile(`^(.*) \((\d+)\)$`)
	seriesNumRE  = regexp.MustCompile(`^(?:(?:book|vol(?:ume)?|part)\.?\s*)?(\d{1,3}(?:\.\d)?)\s*[-._)]\s*(.+)$`)
	yearRE       = regexp.MustCompile(`\s*[\(\[](\d{4})[\)\]]\s*$`)
	partDirRE    = regexp.MustCompile(`(?i)^(?:cd|disc|disk|part)\s*\d+$`)
	comicNumRE   = regexp.MustCompile(`^(.*?)\s+#?(\d{1,4}(?:\.\d)?)(?:\s*\(.*)?$`)
)

// BookDir is the folder of an audiobook part: its own folder, or the one
// above a "CD1" or "Part 2" folder.
func BookDir(rel string) string {
	dir := path.Dir(rel)
	if partDirRE.MatchString(path.Base(dir)) {
		return path.Dir(dir)
	}
	return dir
}

// FromPath reads what folders and the file name say about a book. rel is
// relative to the library folder, "/" separated. A book's folder is the
// file's folder for audiobooks and Calibre libraries; ebooks lying in an
// author's folder are named by their file.
func FromPath(rel string, audio bool) Meta {
	var m Meta
	dir, file := path.Split(rel)
	stem := strings.TrimSuffix(file, path.Ext(file))
	dirs := strings.FieldsFunc(dir, func(r rune) bool { return r == '/' })
	if n := len(dirs); n > 0 && partDirRE.MatchString(dirs[n-1]) {
		dirs = dirs[:n-1] // "Book/CD1/…"
	}
	title := ""
	switch {
	case audio && len(dirs) > 0:
		title = dirs[len(dirs)-1]
		dirs = dirs[:len(dirs)-1]
	case len(dirs) > 0 && calibreDirRE.MatchString(dirs[len(dirs)-1]):
		// Calibre: Author/Title (123)/Title - Author.epub
		title = calibreDirRE.FindStringSubmatch(dirs[len(dirs)-1])[1]
		dirs = dirs[:len(dirs)-1]
	default:
		title = stem
		if a, b, ok := strings.Cut(stem, " - "); ok && len(dirs) == 0 {
			m.Authors, title = []string{clean(a)}, b // "Author - Title.epub"
		}
	}
	if y := yearRE.FindStringSubmatch(title); y != nil {
		m.Date = y[1]
		title = yearRE.ReplaceAllString(title, "")
	}
	// "Author/Series/01 - Title" or "03. Title" inside a series folder.
	if s := seriesNumRE.FindStringSubmatch(title); s != nil {
		m.SeriesIndex, _ = strconv.ParseFloat(s[1], 64)
		title = s[2]
		if len(dirs) >= 2 {
			m.Series = clean(dirs[len(dirs)-1])
			dirs = dirs[:len(dirs)-1]
		}
	}
	if len(dirs) > 0 && len(m.Authors) == 0 {
		m.Authors = []string{clean(dirs[0])}
	}
	m.Title = clean(title)
	return m
}

// ComicFromName reads "Series 012 (2019).cbz" style names.
func ComicFromName(stem string) Meta {
	var m Meta
	if y := yearRE.FindStringSubmatch(stem); y != nil {
		m.Date = y[1]
		stem = yearRE.ReplaceAllString(stem, "")
	}
	if c := comicNumRE.FindStringSubmatch(stem); c != nil {
		m.Series = clean(c[1])
		m.SeriesIndex, _ = strconv.ParseFloat(c[2], 64)
	}
	m.Title = clean(stem)
	return m
}

// Merge fills what the file says from what the path says.
func Merge(file, fromPath Meta) Meta {
	m := file
	if m.Title == "" {
		m.Title = fromPath.Title
	}
	if len(m.Authors) == 0 {
		m.Authors = fromPath.Authors
	}
	if m.Date == "" {
		m.Date = fromPath.Date
	}
	if m.Series == "" {
		m.Series, m.SeriesIndex = fromPath.Series, fromPath.SeriesIndex
	}
	if m.SeriesIndex == 0 && m.Series == fromPath.Series {
		m.SeriesIndex = fromPath.SeriesIndex
	}
	if m.Title == "" {
		m.Title = "Untitled"
	}
	return m
}
