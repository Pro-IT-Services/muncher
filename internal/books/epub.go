// Package books reads what book files say about themselves: EPUB package
// documents (and Calibre's metadata.opf next to a book), comic archives
// with ComicInfo.xml, PDF document information and audiobook tags, with
// folder and file names filling gaps. It is pure Go and reads archives
// with size limits, so a hostile file cannot exhaust memory.
package books

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Meta is what a book file says about the book.
type Meta struct {
	Title       string
	Authors     []string
	Narrators   []string // audiobooks
	Description string
	Publisher   string
	Language    string
	Date        string // YYYY or YYYY-MM-DD
	Subjects    []string
	ISBN        string
	Series      string
	SeriesIndex float64 // 0: none
}

// Year is the year of Date, 0 when unknown.
func (m Meta) Year() int {
	if len(m.Date) < 4 {
		return 0
	}
	y, err := strconv.Atoi(m.Date[:4])
	if err != nil || y < 1000 || y > 3000 {
		return 0
	}
	return y
}

// Entry is a file inside an EPUB, in reading order for the spine.
type Entry struct {
	ID        string `json:"id"`
	Href      string `json:"href"` // path inside the archive
	MediaType string `json:"mediaType"`
}

// TOCEntry is a table-of-contents line.
type TOCEntry struct {
	Title string `json:"title"`
	Href  string `json:"href"` // path inside the archive, maybe with #fragment
	Level int    `json:"level"`
}

// EPUB is an opened EPUB's description.
type EPUB struct {
	Meta
	Spine []Entry
	TOC   []TOCEntry
	Cover string // path inside the archive of the cover image, "" when none
}

// ErrNotBook means the file is not a readable book of its kind.
var ErrNotBook = errors.New("not a readable book")

// MaxEntry is the largest archive entry read into memory or served.
const MaxEntry = 64 << 20

// ReadEntry reads one archive entry, refusing ones larger than limit.
func ReadEntry(f *zip.File, limit int64) ([]byte, error) {
	if f.UncompressedSize64 > uint64(limit) {
		return nil, fmt.Errorf("%s is too large", f.Name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s is too large", f.Name)
	}
	return b, nil
}

// Find returns the archive entry with the given name ("" path cleaned).
func Find(z *zip.Reader, name string) *zip.File {
	name = strings.TrimPrefix(path.Clean("/"+name), "/")
	for _, f := range z.File {
		if f.Name == name {
			return f
		}
	}
	// Some books differ in case from their manifest.
	for _, f := range z.File {
		if strings.EqualFold(f.Name, name) {
			return f
		}
	}
	return nil
}

type opfDoc struct {
	Version  string `xml:"version,attr"`
	Metadata struct {
		Titles      []string   `xml:"title"`
		Description string     `xml:"description"`
		Publisher   string     `xml:"publisher"`
		Languages   []string   `xml:"language"`
		Dates       []string   `xml:"date"`
		Subjects    []string   `xml:"subject"`
		Identifiers []opfIdent `xml:"identifier"`
		Metas       []opfMeta  `xml:"meta"`
	} `xml:"metadata"`
	Manifest []struct {
		ID         string `xml:"id,attr"`
		Href       string `xml:"href,attr"`
		MediaType  string `xml:"media-type,attr"`
		Properties string `xml:"properties,attr"`
	} `xml:"manifest>item"`
	Spine struct {
		Toc   string `xml:"toc,attr"`
		Items []struct {
			IDRef string `xml:"idref,attr"`
		} `xml:"itemref"`
	} `xml:"spine"`
}

type opfCreator struct {
	Name string `xml:",chardata"`
	Role string `xml:"role,attr"` // EPUB 2: opf:role
	ID   string `xml:"id,attr"`
}

type opfIdent struct {
	Value  string `xml:",chardata"`
	Scheme string `xml:"scheme,attr"`
}

type opfMeta struct {
	Name     string `xml:"name,attr"`
	Content  string `xml:"content,attr"`
	Property string `xml:"property,attr"`
	Refines  string `xml:"refines,attr"`
	Value    string `xml:",chardata"`
}

var isbnRE = regexp.MustCompile(`(?:97[89])?\d{9}[\dXx]`)

// ParseOPF reads an OPF package document (an EPUB's, or Calibre's
// metadata.opf). base is the document's folder inside the archive.
func ParseOPF(data []byte, base string) (*EPUB, error) {
	var doc opfDoc
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotBook, err)
	}
	// Creators and their roles (an attribute in EPUB 2, a refining meta
	// in EPUB 3) are read in a pass of their own.
	creators, roles := opfCreators(data)
	e := &EPUB{}
	md := doc.Metadata
	if len(md.Titles) > 0 {
		e.Title = clean(md.Titles[0])
	}
	refinedRole := map[string]string{} // EPUB 3: <meta refines="#id" property="role">
	for _, m := range md.Metas {
		if m.Property == "role" && strings.HasPrefix(m.Refines, "#") {
			refinedRole[strings.TrimPrefix(m.Refines, "#")] = strings.TrimSpace(m.Value)
		}
	}
	for i, c := range creators {
		role := roles[i].role
		if role == "" {
			role = refinedRole[roles[i].id]
		}
		switch strings.ToLower(role) {
		case "", "aut":
			e.Authors = appendName(e.Authors, c)
		case "nrt":
			e.Narrators = appendName(e.Narrators, c)
		}
	}
	e.Description = cleanHTML(md.Description)
	e.Publisher = clean(md.Publisher)
	if len(md.Languages) > 0 {
		e.Language = strings.ToLower(clean(md.Languages[0]))
	}
	for _, d := range md.Dates {
		if d = clean(d); len(d) >= 4 && (e.Date == "" || d < e.Date) {
			e.Date = dateOnly(d)
		}
	}
	for _, s := range md.Subjects {
		e.Subjects = appendName(e.Subjects, s)
	}
	for _, id := range md.Identifiers {
		v := strings.ReplaceAll(clean(id.Value), "-", "")
		if strings.EqualFold(id.Scheme, "isbn") || strings.Contains(strings.ToLower(v), "isbn") || isbnRE.MatchString(v) {
			if m := isbnRE.FindString(v); m != "" {
				e.ISBN = strings.ToUpper(m)
				break
			}
		}
	}
	coverID := ""
	for _, m := range md.Metas {
		switch {
		case m.Name == "calibre:series":
			e.Series = clean(m.Content)
		case m.Name == "calibre:series_index":
			e.SeriesIndex, _ = strconv.ParseFloat(strings.TrimSpace(m.Content), 64)
		case m.Property == "belongs-to-collection":
			e.Series = clean(m.Value)
		case m.Property == "group-position":
			e.SeriesIndex, _ = strconv.ParseFloat(strings.TrimSpace(m.Value), 64)
		case m.Name == "cover":
			coverID = m.Content
		}
	}
	byID := map[string]Entry{}
	tocHref, navHref := "", ""
	for _, it := range doc.Manifest {
		href := resolve(base, it.Href)
		byID[it.ID] = Entry{ID: it.ID, Href: href, MediaType: it.MediaType}
		if strings.Contains(" "+it.Properties+" ", " cover-image ") {
			e.Cover = href
		}
		if strings.Contains(" "+it.Properties+" ", " nav ") {
			navHref = href
		}
		if it.ID == doc.Spine.Toc || it.MediaType == "application/x-dtbncx+xml" {
			tocHref = href
		}
	}
	if e.Cover == "" && coverID != "" {
		if c, ok := byID[coverID]; ok && strings.HasPrefix(c.MediaType, "image/") {
			e.Cover = c.Href
		}
	}
	for _, ref := range doc.Spine.Items {
		if it, ok := byID[ref.IDRef]; ok {
			e.Spine = append(e.Spine, it)
		}
	}
	e.TOC = []TOCEntry{}
	if navHref != "" {
		e.TOC = append(e.TOC, TOCEntry{Href: navHref, Level: -1}) // resolved by OpenEPUB
	} else if tocHref != "" {
		e.TOC = append(e.TOC, TOCEntry{Href: tocHref, Level: -2})
	}
	return e, nil
}

type creatorRole struct{ role, id string }

// opfCreators lists dc:creator names and their roles in document order.
func opfCreators(data []byte) ([]string, []creatorRole) {
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	var names []string
	var roles []creatorRole
	inMeta := false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "metadata" {
				inMeta = true
			}
			if inMeta && t.Name.Local == "creator" {
				var c opfCreator
				if dec.DecodeElement(&c, &t) == nil {
					role := ""
					for _, a := range t.Attr {
						if a.Name.Local == "role" {
							role = a.Value
						}
					}
					names = append(names, c.Name)
					roles = append(roles, creatorRole{role, c.ID})
				}
			}
		case xml.EndElement:
			if t.Name.Local == "metadata" {
				inMeta = false
			}
		}
	}
	return names, roles
}

func resolve(base, href string) string {
	href, _, _ = strings.Cut(href, "#")
	if u, err := urlUnescape(href); err == nil {
		href = u
	}
	return strings.TrimPrefix(path.Clean("/"+path.Join(base, href)), "/")
}

func urlUnescape(s string) (string, error) {
	if !strings.Contains(s, "%") {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			n, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if err != nil {
				return "", err
			}
			b.WriteByte(byte(n))
			i += 2
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String(), nil
}

// OpenEPUB reads an EPUB's package document, spine, contents and cover.
func OpenEPUB(z *zip.Reader) (*EPUB, error) {
	cf := Find(z, "META-INF/container.xml")
	if cf == nil {
		return nil, ErrNotBook
	}
	data, err := ReadEntry(cf, 1<<20)
	if err != nil {
		return nil, err
	}
	var container struct {
		Rootfiles []struct {
			Path string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if err := xml.Unmarshal(data, &container); err != nil || len(container.Rootfiles) == 0 {
		return nil, ErrNotBook
	}
	opfPath := container.Rootfiles[0].Path
	of := Find(z, opfPath)
	if of == nil {
		return nil, ErrNotBook
	}
	data, err = ReadEntry(of, 4<<20)
	if err != nil {
		return nil, err
	}
	e, err := ParseOPF(data, path.Dir(opfPath))
	if err != nil {
		return nil, err
	}
	if len(e.Spine) == 0 {
		return nil, ErrNotBook
	}
	if len(e.TOC) == 1 {
		src := e.TOC[0]
		e.TOC = []TOCEntry{}
		if f := Find(z, src.Href); f != nil {
			if b, err := ReadEntry(f, 4<<20); err == nil {
				if src.Level == -1 {
					e.TOC = parseNav(b, path.Dir(src.Href))
				} else {
					e.TOC = parseNCX(b, path.Dir(src.Href))
				}
			}
		}
	}
	if e.Cover == "" {
		// Older books: an image called cover, or the first image.
		for _, f := range z.File {
			lower := strings.ToLower(f.Name)
			if isImage(lower) && strings.Contains(path.Base(lower), "cover") {
				e.Cover = f.Name
				break
			}
		}
	}
	return e, nil
}

func isImage(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp":
		return true
	}
	return false
}

func parseNCX(data []byte, base string) []TOCEntry {
	type navPoint struct {
		Label   string `xml:"navLabel>text"`
		Content struct {
			Src string `xml:"src,attr"`
		} `xml:"content"`
		Points []navPoint `xml:"navPoint"`
	}
	var doc struct {
		Points []navPoint `xml:"navMap>navPoint"`
	}
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	if dec.Decode(&doc) != nil {
		return []TOCEntry{}
	}
	out := []TOCEntry{}
	var walk func([]navPoint, int)
	walk = func(ps []navPoint, level int) {
		for _, p := range ps {
			if len(out) >= 2000 {
				return
			}
			href, frag, _ := strings.Cut(p.Content.Src, "#")
			h := resolve(base, href)
			if frag != "" {
				h += "#" + frag
			}
			out = append(out, TOCEntry{Title: clean(p.Label), Href: h, Level: level})
			walk(p.Points, level+1)
		}
	}
	walk(doc.Points, 0)
	return out
}

var (
	navLinkRE = regexp.MustCompile(`(?is)<a[^>]*href="([^"]*)"[^>]*>(.*?)</a>`)
	tagRE     = regexp.MustCompile(`(?s)<[^>]*>`)
	tocNavRE  = regexp.MustCompile(`(?is)<nav[^>]*epub:type="toc"[^>]*>(.*?)</nav>`)
)

// parseNav reads an EPUB 3 navigation document's table of contents.
func parseNav(data []byte, base string) []TOCEntry {
	s := string(data)
	if m := tocNavRE.FindStringSubmatch(s); m != nil {
		s = m[1]
	}
	out := []TOCEntry{}
	for _, m := range navLinkRE.FindAllStringSubmatch(s, 2000) {
		href, frag, _ := strings.Cut(m[1], "#")
		h := resolve(base, href)
		if frag != "" {
			h += "#" + frag
		}
		out = append(out, TOCEntry{Title: cleanHTML(m[2]), Href: h})
	}
	return out
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

// cleanHTML turns a description's HTML into plain text.
func cleanHTML(s string) string {
	s = strings.NewReplacer("<br>", "\n", "<br/>", "\n", "<br />", "\n", "</p>", "\n\n").Replace(s)
	s = tagRE.ReplaceAllString(s, "")
	s = strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'", "&nbsp;", " ").Replace(s)
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		lines = append(lines, clean(l))
	}
	out := strings.Join(lines, "\n")
	for strings.Contains(out, "\n\n\n") {
		out = strings.ReplaceAll(out, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(out)
}

func appendName(list []string, name string) []string {
	name = clean(name)
	if name == "" {
		return list
	}
	for _, n := range list {
		if strings.EqualFold(n, name) {
			return list
		}
	}
	return append(list, name)
}

func dateOnly(d string) string {
	if len(d) >= 10 && d[4] == '-' && d[7] == '-' {
		return d[:10]
	}
	return d[:4]
}
