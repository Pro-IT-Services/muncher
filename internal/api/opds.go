package api

import (
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/downloads"
	"muncher/internal/forwarded"
)

// The OPDS 1.2 catalogue: Atom feeds e-reader apps browse and download
// from (KOReader, Thorium, Moon+ Reader, Panels, Chunky …). The root lists
// what was added lately and each book library the person may see; a library
// offers all its books, the latest, authors and series (in series order);
// search goes through an OpenSearch description. Every entry links the
// book's files as they are, and its cover. Everything a feed lists, and
// every file and cover it links, goes through the shared access rules, and
// downloads also need the person's right to download files. The XML is
// written by encoding/xml, so titles and names are always escaped.

const (
	opdsNavType = "application/atom+xml;profile=opds-catalog;kind=navigation"
	opdsAcqType = "application/atom+xml;profile=opds-catalog;kind=acquisition"
	opdsPage    = 50
)

var bookKinds = []domain.ItemKind{domain.ItemBook, domain.ItemAudiobook}

type atomFeed struct {
	XMLName      xml.Name    `xml:"feed"`
	NS           string      `xml:"xmlns,attr"`
	NSDC         string      `xml:"xmlns:dc,attr"`
	NSOS         string      `xml:"xmlns:opensearch,attr"`
	NSOPDS       string      `xml:"xmlns:opds,attr"`
	NSThread     string      `xml:"xmlns:thr,attr"`
	ID           string      `xml:"id"`
	Title        string      `xml:"title"`
	Updated      string      `xml:"updated"`
	Author       atomPerson  `xml:"author"`
	Links        []atomLink  `xml:"link"`
	TotalResults *int        `xml:"opensearch:totalResults,omitempty"`
	ItemsPerPage *int        `xml:"opensearch:itemsPerPage,omitempty"`
	StartIndex   *int        `xml:"opensearch:startIndex,omitempty"`
	Entries      []atomEntry `xml:"entry"`
}

type atomPerson struct {
	Name string `xml:"name"`
	URI  string `xml:"uri,omitempty"`
}

type atomLink struct {
	Rel   string `xml:"rel,attr,omitempty"`
	Href  string `xml:"href,attr"`
	Type  string `xml:"type,attr,omitempty"`
	Title string `xml:"title,attr,omitempty"`
	Count int    `xml:"thr:count,attr,omitempty"`
}

type atomText struct {
	Type string `xml:"type,attr"`
	Text string `xml:",chardata"`
}

type atomCategory struct {
	Term  string `xml:"term,attr"`
	Label string `xml:"label,attr"`
}

type atomEntry struct {
	Title      string         `xml:"title"`
	ID         string         `xml:"id"`
	Updated    string         `xml:"updated"`
	Authors    []atomPerson   `xml:"author"`
	Issued     string         `xml:"dc:issued,omitempty"`
	Categories []atomCategory `xml:"category"`
	Summary    *atomText      `xml:"summary,omitempty"`
	Content    *atomText      `xml:"content,omitempty"`
	Links      []atomLink     `xml:"link"`
}

// opdsCtx is what building one feed needs.
type opdsCtx struct {
	r    *http.Request
	user *domain.User
	base string // scheme and host, for absolute links
	// download: the person may download files (acquisition links).
	download bool
}

func (s *server) opdsContext(r *http.Request) *opdsCtx {
	u := bookUser(r)
	c := &opdsCtx{r: r, user: u, base: forwarded.Scheme(r) + "://" + r.Host}
	if s.Downloads != nil {
		c.download, _, _ = s.Downloads.Allowed(r.Context(), u)
	}
	return c
}

func (c *opdsCtx) abs(p string) string { return c.base + p }

func atomTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// newFeed starts a feed with its self, start, up and search links.
func (c *opdsCtx) newFeed(title, selfType, up string) *atomFeed {
	self := c.r.URL.Path
	if c.r.URL.RawQuery != "" {
		self += "?" + c.r.URL.RawQuery
	}
	f := &atomFeed{NS: "http://www.w3.org/2005/Atom", NSDC: "http://purl.org/dc/terms/",
		NSOS: "http://a9.com/-/spec/opensearch/1.1/", NSOPDS: "http://opds-spec.org/2010/catalog",
		NSThread: "http://purl.org/syndication/thread/1.0",
		ID:       "urn:muncher:opds:" + self, Title: title, Updated: atomTime(time.Now()), Author: atomPerson{Name: "Muncher"},
		Links: []atomLink{
			{Rel: "self", Href: c.abs(self), Type: selfType},
			{Rel: "start", Href: c.abs("/opds/"), Type: opdsNavType, Title: "Muncher"},
			{Rel: "search", Href: c.abs("/opds/opensearch.xml"), Type: "application/opensearchdescription+xml", Title: "Search"},
		}}
	if up != "" {
		f.Links = append(f.Links, atomLink{Rel: "up", Href: c.abs(up), Type: opdsNavType})
	}
	return f
}

func writeFeed(w http.ResponseWriter, f *atomFeed, contentType string) {
	b, err := xml.MarshalIndent(f, "", " ")
	if err != nil {
		plainError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, no-cache")
	_, _ = w.Write([]byte(xml.Header))
	_, _ = w.Write(b)
}

func navEntry(c *opdsCtx, id, title, about, href, linkType, rel string) atomEntry {
	e := atomEntry{Title: title, ID: "urn:muncher:opds:" + id, Updated: atomTime(time.Now()),
		Links: []atomLink{{Rel: rel, Href: c.abs(href), Type: linkType}}}
	if about != "" {
		e.Content = &atomText{Type: "text", Text: about}
	}
	return e
}

// page reads ?page= (1 from the start).
func opdsPageOf(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || n < 1 {
		return 1
	}
	return min(n, 100000)
}

// paginate adds the OpenSearch counts and first, previous, next and last
// links for a feed of total entries shown opdsPage at a time.
func paginate(c *opdsCtx, f *atomFeed, total, page int, feedType string) {
	per, start := opdsPage, (page-1)*opdsPage+1
	f.TotalResults, f.ItemsPerPage, f.StartIndex = &total, &per, &start
	last := max(1, (total+opdsPage-1)/opdsPage)
	link := func(rel string, n int) {
		q := c.r.URL.Query()
		q.Set("page", strconv.Itoa(n))
		f.Links = append(f.Links, atomLink{Rel: rel, Href: c.abs(c.r.URL.Path + "?" + q.Encode()), Type: feedType})
	}
	link("first", 1)
	if page > 1 {
		link("previous", min(page-1, last))
	}
	if page < last {
		link("next", page+1)
	}
	link("last", last)
}

// ── feeds ────────────────────────────────────────────────────────────────

// opdsLibraries lists the book libraries the person may see.
func (s *server) opdsLibraries(ctx context.Context, u *domain.User) ([]*domain.Library, error) {
	all, err := s.Store.Libraries().List(ctx)
	if err != nil {
		return nil, err
	}
	var out []*domain.Library
	for _, l := range all {
		if l.Kind != domain.LibraryBooks {
			continue
		}
		ok, err := s.Store.Users().LibraryVisible(ctx, u.ID, l.ID)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, l)
		}
	}
	return out, nil
}

// opdsLibrary is the {id} book library, if the person may see it.
func (s *server) opdsLibrary(w http.ResponseWriter, r *http.Request) (*domain.Library, bool) {
	ctx := r.Context()
	lib, err := s.Store.Libraries().Get(ctx, r.PathValue("id"))
	if err == nil && lib.Kind == domain.LibraryBooks {
		var ok bool
		if ok, err = s.Store.Users().LibraryVisible(ctx, bookUser(r).ID, lib.ID); err == nil && ok {
			return lib, true
		}
	}
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		s.Log.Error("opds library", "err", err)
		plainError(w, http.StatusInternalServerError, "internal server error")
		return nil, false
	}
	plainError(w, http.StatusNotFound, "not found")
	return nil, false
}

func (s *server) opdsFailed(w http.ResponseWriter, what string, err error) {
	s.Log.Error(what, "err", err)
	plainError(w, http.StatusInternalServerError, "internal server error")
}

func (s *server) opdsRoot(w http.ResponseWriter, r *http.Request) {
	c := s.opdsContext(r)
	libs, err := s.opdsLibraries(r.Context(), c.user)
	if err != nil {
		s.opdsFailed(w, "opds libraries", err)
		return
	}
	f := c.newFeed("Muncher", opdsNavType, "")
	f.Entries = append(f.Entries, navEntry(c, "recent", "Recently added", "The latest books and audiobooks",
		"/opds/recent", opdsAcqType, "http://opds-spec.org/sort/new"))
	for _, l := range libs {
		f.Entries = append(f.Entries, navEntry(c, "library:"+l.ID, l.Name, "", "/opds/libraries/"+l.ID, opdsNavType, "subsection"))
	}
	writeFeed(w, f, opdsNavType)
}

func (s *server) opdsLibraryNav(w http.ResponseWriter, r *http.Request) {
	lib, ok := s.opdsLibrary(w, r)
	if !ok {
		return
	}
	c := s.opdsContext(r)
	base := "/opds/libraries/" + lib.ID
	f := c.newFeed(lib.Name, opdsNavType, "/opds/")
	f.Entries = []atomEntry{
		navEntry(c, base+":all", "All books", "By title", base+"/books", opdsAcqType, "subsection"),
		navEntry(c, base+":new", "Recently added", "Newest first", base+"/books?sort=added", opdsAcqType, "http://opds-spec.org/sort/new"),
		navEntry(c, base+":authors", "Authors", "", base+"/authors", opdsNavType, "subsection"),
		navEntry(c, base+":series", "Series", "", base+"/series", opdsNavType, "subsection"),
	}
	writeFeed(w, f, opdsNavType)
}

// opdsQueryFeed answers an acquisition feed of an item query, a page at a time.
func (s *server) opdsQueryFeed(w http.ResponseWriter, r *http.Request, c *opdsCtx, title, up string, q domain.ItemQuery) {
	page := opdsPageOf(r)
	q.UserID, q.Kinds, q.Limit, q.Offset = c.user.ID, bookKinds, opdsPage, (page-1)*opdsPage
	ids, total, err := s.Store.Items().Query(r.Context(), q)
	if err != nil {
		s.opdsFailed(w, "opds query", err)
		return
	}
	cards, err := s.Store.Items().Cards(r.Context(), c.user.ID, ids)
	if err != nil {
		s.opdsFailed(w, "opds cards", err)
		return
	}
	f := c.newFeed(title, opdsAcqType, up)
	paginate(c, f, int(total), page, opdsAcqType)
	if err := s.opdsEntries(r.Context(), c, f, cards); err != nil {
		s.opdsFailed(w, "opds entries", err)
		return
	}
	writeFeed(w, f, opdsAcqType)
}

func (s *server) opdsRecent(w http.ResponseWriter, r *http.Request) {
	c := s.opdsContext(r)
	libs, err := s.opdsLibraries(r.Context(), c.user)
	if err != nil {
		s.opdsFailed(w, "opds libraries", err)
		return
	}
	q := domain.ItemQuery{Sort: domain.QuerySortAdded, Desc: true}
	for _, l := range libs {
		q.LibraryIDs = append(q.LibraryIDs, l.ID)
	}
	if len(q.LibraryIDs) == 0 {
		// No library at all: an empty list would mean every library.
		f := c.newFeed("Recently added", opdsAcqType, "/opds/")
		paginate(c, f, 0, 1, opdsAcqType)
		writeFeed(w, f, opdsAcqType)
		return
	}
	s.opdsQueryFeed(w, r, c, "Recently added", "/opds/", q)
}

func (s *server) opdsLibraryBooks(w http.ResponseWriter, r *http.Request) {
	lib, ok := s.opdsLibrary(w, r)
	if !ok {
		return
	}
	c := s.opdsContext(r)
	q := domain.ItemQuery{LibraryIDs: []string{lib.ID}, Sort: domain.QuerySortTitle}
	title := lib.Name
	if r.URL.Query().Get("sort") == "added" {
		q.Sort, q.Desc = domain.QuerySortAdded, true
		title = lib.Name + ": recently added"
	}
	s.opdsQueryFeed(w, r, c, title, "/opds/libraries/"+lib.ID, q)
}

func (s *server) opdsAuthors(w http.ResponseWriter, r *http.Request) {
	lib, ok := s.opdsLibrary(w, r)
	if !ok {
		return
	}
	c := s.opdsContext(r)
	people, err := s.Store.Metadata().LibraryPeople(r.Context(), c.user.ID, lib.ID, "author")
	if err != nil {
		s.opdsFailed(w, "opds authors", err)
		return
	}
	base := "/opds/libraries/" + lib.ID
	f := c.newFeed(lib.Name+": authors", opdsNavType, base)
	page := opdsPageOf(r)
	paginate(c, f, len(people), page, opdsNavType)
	for _, p := range people[min(len(people), (page-1)*opdsPage):min(len(people), page*opdsPage)] {
		e := navEntry(c, "author:"+p.ID, p.Name, strconv.FormatInt(p.Credits, 10)+" books", base+"/authors/"+p.ID, opdsAcqType, "subsection")
		e.Links[0].Count = int(p.Credits)
		f.Entries = append(f.Entries, e)
	}
	writeFeed(w, f, opdsNavType)
}

func (s *server) opdsAuthor(w http.ResponseWriter, r *http.Request) {
	lib, ok := s.opdsLibrary(w, r)
	if !ok {
		return
	}
	c := s.opdsContext(r)
	person, err := s.Store.Metadata().GetPerson(r.Context(), r.PathValue("person"))
	if err != nil {
		plainError(w, http.StatusNotFound, "not found")
		return
	}
	q := domain.ItemQuery{UserID: c.user.ID, LibraryIDs: []string{lib.ID}, PersonID: person.ID, Kinds: bookKinds, Limit: 1}
	// Someone with no book here the person may see is not shown, not even by name.
	if _, n, err := s.Store.Items().Query(r.Context(), q); err != nil || n == 0 {
		plainError(w, http.StatusNotFound, "not found")
		return
	}
	s.opdsQueryFeed(w, r, c, person.Name, "/opds/libraries/"+lib.ID+"/authors",
		domain.ItemQuery{LibraryIDs: []string{lib.ID}, PersonID: person.ID, Sort: domain.QuerySortTitle})
}

func (s *server) opdsSeriesList(w http.ResponseWriter, r *http.Request) {
	lib, ok := s.opdsLibrary(w, r)
	if !ok {
		return
	}
	c := s.opdsContext(r)
	cols, err := s.Store.Metadata().LibraryCollections(r.Context(), c.user.ID, lib.ID)
	if err != nil {
		s.opdsFailed(w, "opds series", err)
		return
	}
	f := c.newFeed(lib.Name+": series", opdsNavType, "/opds/libraries/"+lib.ID)
	page := opdsPageOf(r)
	paginate(c, f, len(cols), page, opdsNavType)
	for _, col := range cols[min(len(cols), (page-1)*opdsPage):min(len(cols), page*opdsPage)] {
		e := navEntry(c, "series:"+col.ID, col.Title, strconv.FormatInt(col.Items, 10)+" books", "/opds/series/"+col.ID, opdsAcqType, "subsection")
		e.Links[0].Count = int(col.Items)
		f.Entries = append(f.Entries, e)
	}
	writeFeed(w, f, opdsNavType)
}

// opdsSeries lists a series in its order: by number, then as the
// collection orders the rest.
func (s *server) opdsSeries(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c := s.opdsContext(r)
	col, err := s.Store.Metadata().GetCollection(ctx, r.PathValue("id"))
	if err != nil {
		plainError(w, http.StatusNotFound, "not found")
		return
	}
	lib, err := s.Store.Libraries().Get(ctx, col.LibraryID)
	visible := false
	if err == nil && lib.Kind == domain.LibraryBooks {
		visible, err = s.Store.Users().LibraryVisible(ctx, c.user.ID, lib.ID)
	}
	if err != nil || !visible {
		plainError(w, http.StatusNotFound, "not found")
		return
	}
	all, err := s.Store.Metadata().CollectionCards(ctx, c.user.ID, col.ID)
	if err != nil {
		s.opdsFailed(w, "opds series", err)
		return
	}
	cards := all[:0]
	for _, card := range all {
		if card.Kind.Book() {
			cards = append(cards, card)
		}
	}
	if len(cards) == 0 {
		plainError(w, http.StatusNotFound, "not found")
		return
	}
	sort.SliceStable(cards, func(i, j int) bool {
		a, b := cards[i].IndexNumber, cards[j].IndexNumber
		switch {
		case a != nil && b != nil:
			return *a < *b
		default:
			return a != nil && b == nil
		}
	})
	page := opdsPageOf(r)
	f := c.newFeed(col.Title, opdsAcqType, "/opds/libraries/"+lib.ID+"/series")
	paginate(c, f, len(cards), page, opdsAcqType)
	if err := s.opdsEntries(ctx, c, f, cards[min(len(cards), (page-1)*opdsPage):min(len(cards), page*opdsPage)]); err != nil {
		s.opdsFailed(w, "opds entries", err)
		return
	}
	writeFeed(w, f, opdsAcqType)
}

// opdsSearch finds books by title, author or series.
func (s *server) opdsSearch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c := s.opdsContext(r)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 200 {
		q = q[:200]
	}
	f := c.newFeed("Search: "+q, opdsAcqType, "/opds/")
	var cards []*domain.ItemCard
	if q != "" {
		found, err := s.Store.Metadata().Search(ctx, c.user.ID, q, 500)
		if err != nil {
			s.opdsFailed(w, "opds search", err)
			return
		}
		for _, card := range found {
			if card.Kind.Book() {
				cards = append(cards, card)
			}
		}
	}
	page := opdsPageOf(r)
	paginate(c, f, len(cards), page, opdsAcqType)
	if err := s.opdsEntries(ctx, c, f, cards[min(len(cards), (page-1)*opdsPage):min(len(cards), page*opdsPage)]); err != nil {
		s.opdsFailed(w, "opds entries", err)
		return
	}
	writeFeed(w, f, opdsAcqType)
}

type openSearchDescription struct {
	XMLName     xml.Name `xml:"OpenSearchDescription"`
	NS          string   `xml:"xmlns,attr"`
	ShortName   string   `xml:"ShortName"`
	Description string   `xml:"Description"`
	InputEnc    string   `xml:"InputEncoding"`
	OutputEnc   string   `xml:"OutputEncoding"`
	URL         struct {
		Type     string `xml:"type,attr"`
		Template string `xml:"template,attr"`
	} `xml:"Url"`
}

func (s *server) opdsOpenSearch(w http.ResponseWriter, r *http.Request) {
	c := s.opdsContext(r)
	d := openSearchDescription{NS: "http://a9.com/-/spec/opensearch/1.1/", ShortName: "Muncher",
		Description: "Search the books on this Muncher server", InputEnc: "UTF-8", OutputEnc: "UTF-8"}
	d.URL.Type = opdsAcqType
	d.URL.Template = c.abs("/opds/search") + "?q={searchTerms}"
	b, _ := xml.MarshalIndent(d, "", " ")
	w.Header().Set("Content-Type", "application/opensearchdescription+xml")
	w.Header().Set("Cache-Control", "private, no-cache")
	_, _ = w.Write([]byte(xml.Header))
	_, _ = w.Write(b)
}

// ── entries ──────────────────────────────────────────────────────────────

// bookFileTypes are the content types of book and audiobook files.
var bookFileTypes = map[string]string{
	".epub": "application/epub+zip", ".pdf": "application/pdf",
	".cbz": "application/vnd.comicbook+zip", ".cbr": "application/vnd.comicbook-rar",
	".mp3": "audio/mpeg", ".m4b": "audio/mp4", ".m4a": "audio/mp4", ".mp4": "audio/mp4", ".aac": "audio/aac",
	".flac": "audio/flac", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg", ".wav": "audio/wav",
}

func bookFileType(p string) string {
	if t := bookFileTypes[strings.ToLower(path.Ext(p))]; t != "" {
		return t
	}
	return "application/octet-stream"
}

// opdsEntries adds an acquisition entry for each card: title, authors,
// description, genres, cover and the files (one link per format; an
// audiobook's parts in order).
func (s *server) opdsEntries(ctx context.Context, c *opdsCtx, f *atomFeed, cards []*domain.ItemCard) error {
	for _, card := range cards {
		it, err := s.Store.Items().Get(ctx, card.ID)
		if err != nil {
			return err
		}
		e := atomEntry{Title: it.Title, ID: "urn:uuid:" + it.ID, Updated: atomTime(it.UpdatedAt)}
		if it.PremiereDate != "" {
			e.Issued = it.PremiereDate
		} else if it.Year != nil {
			e.Issued = strconv.Itoa(*it.Year)
		}
		credits, err := s.Store.Metadata().ItemCredits(ctx, it.ID)
		if err != nil {
			return err
		}
		for _, cr := range credits {
			if cr.Role == "author" {
				e.Authors = append(e.Authors, atomPerson{Name: cr.Name})
			}
		}
		tags, err := s.Store.Metadata().ItemTags(ctx, it.ID)
		if err != nil {
			return err
		}
		for _, t := range tags {
			if t.Kind == "genre" {
				e.Categories = append(e.Categories, atomCategory{Term: t.Name, Label: t.Name})
			}
		}
		if it.Overview != "" {
			e.Summary = &atomText{Type: "text", Text: it.Overview}
		}
		if card.PosterID != "" {
			href := c.abs("/opds/images/" + card.PosterID)
			e.Links = append(e.Links, atomLink{Rel: "http://opds-spec.org/image", Href: href, Type: "image/jpeg"},
				atomLink{Rel: "http://opds-spec.org/image/thumbnail", Href: href, Type: "image/jpeg"})
		}
		if c.download {
			links, err := s.opdsFileLinks(ctx, c, it)
			if err != nil {
				return err
			}
			e.Links = append(e.Links, links...)
		}
		f.Entries = append(f.Entries, e)
	}
	return nil
}

func (s *server) opdsFileLinks(ctx context.Context, c *opdsCtx, it *domain.Item) ([]atomLink, error) {
	versions, err := s.Store.Media().ListVersions(ctx, it.ID)
	if err != nil {
		return nil, err
	}
	var out []atomLink
	for _, v := range versions {
		files, err := s.Store.Media().ListFilesByVersion(ctx, v.ID)
		if err != nil {
			return nil, err
		}
		var present []*domain.MediaFile
		for _, fl := range files {
			if fl.MissingSince == nil {
				present = append(present, fl)
			}
		}
		for i, fl := range present {
			ext := strings.TrimPrefix(strings.ToLower(path.Ext(fl.Path)), ".")
			suffix, title := "", strings.ToUpper(ext)
			if len(present) > 1 {
				suffix = "- Part " + strconv.Itoa(i+1)
				title += " " + suffix
			}
			name := downloads.FileName(it, "", suffix, ext)
			out = append(out, atomLink{Rel: "http://opds-spec.org/acquisition", Type: bookFileType(fl.Path), Title: title,
				Href: c.abs("/opds/files/" + fl.ID + "/" + url.PathEscape(name))})
		}
	}
	return out, nil
}

// ── files and covers ─────────────────────────────────────────────────────

// opdsBookOf returns the book or audiobook a file belongs to, if the person
// may see it.
func (s *server) opdsVisibleBook(ctx context.Context, u *domain.User, itemID string) (*domain.Item, bool) {
	it, err := s.Store.Items().Get(ctx, itemID)
	if err != nil || !it.Kind.Book() {
		return nil, false
	}
	ok, err := s.Store.Items().Visible(ctx, u.ID, it.ID)
	return it, err == nil && ok
}

// opdsFile sends a book file as it is: only a catalogued file of a book the
// person may see, opened inside its library folder, and only for people who
// may download files.
func (s *server) opdsFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := bookUser(r)
	f, err := s.Store.Media().GetFile(ctx, r.PathValue("id"))
	if err != nil {
		plainError(w, http.StatusNotFound, "not found")
		return
	}
	v, err := s.Store.Media().GetVersion(ctx, f.VersionID)
	if err != nil {
		plainError(w, http.StatusNotFound, "not found")
		return
	}
	it, ok := s.opdsVisibleBook(ctx, u, v.ItemID)
	if !ok {
		plainError(w, http.StatusNotFound, "not found")
		return
	}
	if s.Downloads == nil {
		plainError(w, http.StatusForbidden, "downloads are not available")
		return
	}
	if may, _, err := s.Downloads.Allowed(ctx, u); err != nil || !may {
		plainError(w, http.StatusForbidden, "you may not download files from this server")
		return
	}
	fh, _, f, err := s.openSafe(r, f.ID)
	if err != nil {
		plainError(w, http.StatusNotFound, "file not available")
		return
	}
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(f.Path)), ".")
	name := downloads.FileName(it, "", "", ext)
	// Readers fetch a book in ranges, or ask first with HEAD: only a whole
	// download is noted, once an hour per person and file.
	if r.Method == http.MethodGet && r.Header.Get("Range") == "" && opdsDownloads.first(u.ID+"|"+f.ID, time.Now(), time.Hour) {
		s.Activity.Add(ctx, u.ID, "info", "download.original", u.Username+" downloaded "+name+" (OPDS)", nil)
	}
	attachment(w, r, fh, name, bookFileType(f.Path))
}

// opdsDownloads remembers the downloads noted in the activity log lately.
var opdsDownloads recentSet

// recentSet remembers keys for a while.
type recentSet struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// first reports whether key was not seen within every, and remembers it.
func (s *recentSet) first(key string, now time.Time, every time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[string]time.Time{}
	}
	if t, ok := s.seen[key]; ok && now.Sub(t) < every {
		return false
	}
	if len(s.seen) > 10000 {
		for k, t := range s.seen {
			if now.Sub(t) >= every {
				delete(s.seen, k)
			}
		}
	}
	s.seen[key] = now
	return true
}

// opdsImage sends a book's cover.
func (s *server) opdsImage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	img, err := s.Store.Metadata().GetImage(ctx, r.PathValue("id"))
	if err != nil || img.ItemID == "" {
		plainError(w, http.StatusNotFound, "not found")
		return
	}
	if _, ok := s.opdsVisibleBook(ctx, bookUser(r), img.ItemID); !ok {
		plainError(w, http.StatusNotFound, "not found")
		return
	}
	s.image(w, r)
}
