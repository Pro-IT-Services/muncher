package app

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"muncher/internal/books"
)

// ── OPDS and KOReader sync as e-readers use them ──────────────────────────

type opdsLink struct {
	Rel   string `xml:"rel,attr"`
	Href  string `xml:"href,attr"`
	Type  string `xml:"type,attr"`
	Title string `xml:"title,attr"`
}

type opdsEntry struct {
	Title   string `xml:"title"`
	ID      string `xml:"id"`
	Authors []struct {
		Name string `xml:"name"`
	} `xml:"author"`
	Summary string     `xml:"summary"`
	Links   []opdsLink `xml:"link"`
}

type opdsFeed struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	Title   string      `xml:"title"`
	Total   int         `xml:"http://a9.com/-/spec/opensearch/1.1/ totalResults"`
	Links   []opdsLink  `xml:"link"`
	Entries []opdsEntry `xml:"entry"`
}

func (f *opdsFeed) link(rel string) string {
	for _, l := range f.Links {
		if l.Rel == rel {
			return l.Href
		}
	}
	return ""
}

func (f *opdsFeed) entry(title string) *opdsEntry {
	for i := range f.Entries {
		if f.Entries[i].Title == title {
			return &f.Entries[i]
		}
	}
	return nil
}

func (e *opdsEntry) link(rel string) *opdsLink {
	for i := range e.Links {
		if e.Links[i].Rel == rel {
			return &e.Links[i]
		}
	}
	return nil
}

// reader makes requests as an e-reader: HTTP Basic, or KOReader's headers.
type reader struct {
	t          *testing.T
	base       string
	user, pass string
	hdr        map[string]string
}

func (rd *reader) get(method, url string, body any) (*http.Response, []byte) {
	rd.t.Helper()
	if strings.HasPrefix(url, "/") {
		url = rd.base + url
	}
	var b io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		b = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, url, b)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if rd.user != "" {
		req.SetBasicAuth(rd.user, rd.pass)
	}
	for k, v := range rd.hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		rd.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp, out
}

// feed fetches and parses a feed, which must be well-formed Atom.
func (rd *reader) feed(url, kind string) *opdsFeed {
	rd.t.Helper()
	resp, body := rd.get("GET", url, nil)
	if resp.StatusCode != 200 {
		rd.t.Fatalf("GET %s: %d %s", url, resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/atom+xml;profile=opds-catalog;kind="+kind {
		rd.t.Fatalf("GET %s: content type %q", url, ct)
	}
	var f opdsFeed
	if err := xml.Unmarshal(body, &f); err != nil {
		rd.t.Fatalf("GET %s: not well-formed: %v\n%s", url, err, body)
	}
	return &f
}

// kosync calls the KOReader sync server as KOReader does.
func (rd *reader) kosync(method, path string, body any, want int) map[string]any {
	rd.t.Helper()
	resp, raw := rd.get(method, "/kosync"+path, body)
	if resp.StatusCode != want {
		rd.t.Fatalf("%s /kosync%s: %d, want %d: %s", method, path, resp.StatusCode, want, raw)
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		rd.t.Fatalf("%s /kosync%s: not JSON: %s", method, path, raw)
	}
	return out
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// writeEPUB writes a small EPUB with two chapters.
func writeEPUB(t *testing.T, p, title, author, series string, index int, date string, cover []byte) {
	t.Helper()
	esc := func(s string) string {
		var b bytes.Buffer
		xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	meta := fmt.Sprintf(`<dc:title>%s</dc:title><dc:creator opf:role="aut">%s</dc:creator><dc:date>%s</dc:date>
<dc:description>About %s.</dc:description><dc:subject>Fantasy</dc:subject>`, esc(title), esc(author), date, esc(title))
	if series != "" {
		meta += fmt.Sprintf(`<meta name="calibre:series" content="%s"/><meta name="calibre:series_index" content="%d"/>`, series, index)
	}
	manifest := `<item id="c1" href="one.xhtml" media-type="application/xhtml+xml"/><item id="c2" href="two.xhtml" media-type="application/xhtml+xml"/>`
	files := [][2]string{{"mimetype", "application/epub+zip"},
		{"META-INF/container.xml", `<container><rootfiles><rootfile full-path="OPS/book.opf"/></rootfiles></container>`},
		{"OPS/one.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>1</title></head><body><p>One.</p></body></html>`},
		{"OPS/two.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>2</title></head><body><p>Two.</p></body></html>`}}
	if cover != nil {
		meta += `<meta name="cover" content="cov"/>`
		manifest += `<item id="cov" href="cover.jpg" media-type="image/jpeg"/>`
		files = append(files, [2]string{"OPS/cover.jpg", string(cover)})
	}
	files = append(files, [2]string{"OPS/book.opf", `<package version="2.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf">` +
		meta + `</metadata><manifest>` + manifest + `</manifest><spine><itemref idref="c1"/><itemref idref="c2"/></spine></package>`})
	zipFile(t, p, files)
}

// TestBookApps: app passwords, the OPDS catalogue and KOReader sync, with
// the access rules, the scope of app passwords and the sign-in limits.
func TestBookApps(t *testing.T) {
	t.Setenv("MUNCHER_TMDB_KEY", "")
	t.Setenv("MUNCHER_JELLYFIN_LISTEN", "127.0.0.1:0")
	owner, _, stop := setUp(t)
	defer stop()

	media, secret := t.TempDir(), t.TempDir()
	var jpg bytes.Buffer
	jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 20, 30)), nil)
	wizard := filepath.Join(media, "Ursula K. Le Guin", "A Wizard of Earthsea (7)", "A Wizard of Earthsea - Ursula K. Le Guin.epub")
	writeEPUB(t, wizard, "A Wizard of Earthsea", "Ursula K. Le Guin", "Earthsea", 1, "1968", jpg.Bytes())
	// Dated earlier, numbered later: the series still lists it second.
	writeEPUB(t, filepath.Join(media, "Ursula K. Le Guin", "The Tombs of Atuan (8)", "The Tombs of Atuan - Ursula K. Le Guin.epub"),
		"The Tombs of Atuan", "Ursula K. Le Guin", "Earthsea", 2, "1960", nil)
	writeEPUB(t, filepath.Join(media, "Kids", "Tom and Jerry.epub"), `Tom & Jerry <"Quotes">`, "A & B", "", 0, "2001", nil)
	zipFile(t, filepath.Join(media, "Comics", "Saga 001 (2012).cbz"), [][2]string{{"p1.jpg", jpg.String()}, {"p2.jpg", jpg.String()}})
	os.MkdirAll(filepath.Join(media, "Manuals"), 0o755)
	for i := 1; i <= 55; i++ {
		os.WriteFile(filepath.Join(media, "Manuals", fmt.Sprintf("Guide %02d.pdf", i)),
			[]byte(fmt.Sprintf("%%PDF-1.4\n<< /Title (Guide %02d) /Author (Jane Doe) >>\n%%%%EOF", i)), 0o644)
	}
	writeEPUB(t, filepath.Join(secret, "Hidden Book.epub"), "Hidden Book", "Someone Else", "", 0, "2020", nil)

	lib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Books & More", "kind": "book", "paths": []string{media}}, 201)["id"].(string)
	secretLib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Secret", "kind": "book", "paths": []string{secret}}, 201)["id"].(string)
	waitIdle(t, owner)
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "bob", "password": "bobs long passphrase",
		"allLibraries": false, "libraryIds": []string{lib}}, 201)
	bob := signIn(t, owner, "bob", "bobs long passphrase")

	// App passwords: made with the account password, listed without the
	// password, one name required.
	const bobPass = "bobs long passphrase"
	if e := bob.do("POST", "/api/v1/me/app-passwords", map[string]any{"name": "Kobo"}, 422); errCode(e) != "wrong_password" {
		t.Fatalf("made without the account password: %v", e)
	}
	bob.do("POST", "/api/v1/me/app-passwords", map[string]any{"name": "Kobo", "password": "not it at all"}, 422)
	bob.do("POST", "/api/v1/me/app-passwords", map[string]any{"name": "", "password": bobPass}, 422)
	if e := owner.do("POST", "/api/v1/me/app-passwords", map[string]any{"name": "x", "password": "a good long phrase"}, 422); errCode(e) != "totp_required" {
		t.Fatalf("made without the second factor: %v", e)
	}
	made := bob.do("POST", "/api/v1/me/app-passwords", map[string]any{"name": "Kobo", "password": bobPass}, 201)
	pw := made["password"].(string)
	if len(pw) != 29 || made["appPassword"].(map[string]any)["scope"] != "books" {
		t.Fatalf("made: %v", made)
	}
	list := decodeList(t, bob, "/api/v1/me/app-passwords")
	if len(list) != 1 || list[0]["name"] != "Kobo" || strings.Contains(fmt.Sprint(list), pw) {
		t.Fatalf("list: %v", list)
	}
	if others := decodeList(t, owner, "/api/v1/me/app-passwords"); len(others) != 0 {
		t.Fatalf("the owner sees bob's app passwords: %v", others)
	}

	ereader := &reader{t: t, base: owner.base, user: "bob", pass: pw}

	// Signing in: an app password only.
	for _, bad := range []*reader{
		{t: t, base: owner.base},
		{t: t, base: owner.base, user: "bob", pass: "bobs long passphrase"},
		{t: t, base: owner.base, user: "bob", pass: strings.Replace(pw, pw[:4], "aaaa", 1)},
		{t: t, base: owner.base, user: "owner", pass: pw},
	} {
		resp, _ := bad.get("GET", "/opds/", nil)
		if resp.StatusCode != 401 || !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Basic ") {
			t.Fatalf("OPDS as %q: %d %q", bad.user, resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
		}
	}
	if resp, _ := getBody(t, bob, "/opds/"); resp.StatusCode != 401 {
		t.Fatalf("OPDS with the session cookie: %d", resp.StatusCode)
	}

	// The root: recently added, and the libraries bob may see.
	root := ereader.feed("/opds/", "navigation")
	if root.link("search") == "" || root.link("start") == "" || len(root.Entries) != 2 || root.Entries[1].Title != "Books & More" ||
		root.entry("Secret") != nil {
		t.Fatalf("root: %+v", root)
	}
	if f := ereader.feed("/opds", "navigation"); len(f.Entries) != 2 {
		t.Fatalf("/opds: %+v", f)
	}
	nav := ereader.feed(root.Entries[1].Links[0].Href, "navigation")
	if len(nav.Entries) != 4 || nav.link("up") == "" {
		t.Fatalf("library: %+v", nav)
	}

	// All books, a page at a time, everything escaped.
	all := ereader.feed(nav.entry("All books").Links[0].Href, "acquisition")
	if all.Total != 59 || len(all.Entries) != 50 || all.link("next") == "" || all.link("previous") != "" {
		t.Fatalf("first page: total %d, %d entries, next %q", all.Total, len(all.Entries), all.link("next"))
	}
	page2 := ereader.feed(all.link("next"), "acquisition")
	if len(page2.Entries) != 9 || page2.link("next") != "" || page2.link("previous") == "" {
		t.Fatalf("second page: %d entries", len(page2.Entries))
	}
	entries := append(all.Entries, page2.Entries...)
	byTitle := map[string]opdsEntry{}
	for _, e := range entries {
		byTitle[e.Title] = e
	}
	tom, ok := byTitle[`Tom & Jerry <"Quotes">`]
	if !ok || len(tom.Authors) != 1 || tom.Authors[0].Name != "A & B" {
		t.Fatalf("escaped title: %v", byTitle)
	}
	resp, raw := ereader.get("GET", "/opds/search?q=jerry", nil)
	if resp.StatusCode != 200 || !bytes.Contains(raw, []byte("Tom &amp; Jerry &lt;")) {
		t.Fatalf("title not escaped")
	}
	ws, ok := byTitle["A Wizard of Earthsea"]
	if !ok || ws.Summary != "About A Wizard of Earthsea." || len(ws.Authors) != 1 || ws.Authors[0].Name != "Ursula K. Le Guin" {
		t.Fatalf("wizard: %+v", ws)
	}
	if byTitle["Hidden Book"].Title != "" {
		t.Fatal("a book of another library is listed")
	}
	types := map[string]string{"A Wizard of Earthsea": "application/epub+zip", "Guide 01": "application/pdf",
		"Saga 001": "application/vnd.comicbook+zip"}
	for title, want := range types {
		e := byTitle[title]
		if a := e.link("http://opds-spec.org/acquisition"); a == nil || a.Type != want {
			t.Fatalf("%s: acquisition %+v", title, e.Links)
		}
	}

	// The book as it is, and its cover.
	acq := ws.link("http://opds-spec.org/acquisition")
	resp, raw = ereader.get("GET", acq.Href, nil)
	want, _ := os.ReadFile(wizard)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/epub+zip" || !bytes.Equal(raw, want) ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), "A Wizard of Earthsea (1968).epub") {
		t.Fatalf("download: %d %s %q", resp.StatusCode, resp.Header.Get("Content-Type"), resp.Header.Get("Content-Disposition"))
	}
	// Again, in ranges and with HEAD, as readers do: noted once only.
	ereader.get("GET", acq.Href, nil)
	ereader.hdr = map[string]string{"Range": "bytes=0-99"}
	if resp, raw = ereader.get("GET", acq.Href, nil); resp.StatusCode != 206 || len(raw) != 100 {
		t.Fatalf("range: %d %d", resp.StatusCode, len(raw))
	}
	ereader.hdr = nil
	ereader.get("HEAD", acq.Href, nil)
	cover := ws.link("http://opds-spec.org/image")
	thumb := ws.link("http://opds-spec.org/image/thumbnail")
	if cover == nil || thumb == nil {
		t.Fatalf("no cover links: %+v", ws.Links)
	}
	if resp, _ = ereader.get("GET", cover.Href, nil); resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "image/") {
		t.Fatalf("cover: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	// Recently added, newest first, only what bob may see.
	if recent := ereader.feed(root.Entries[0].Links[0].Href, "acquisition"); recent.Total != 59 {
		t.Fatalf("recent: %d", recent.Total)
	}

	// Authors and series (in series order).
	authors := ereader.feed(nav.entry("Authors").Links[0].Href, "navigation")
	ug := authors.entry("Ursula K. Le Guin")
	if ug == nil || authors.entry("Someone Else") != nil {
		t.Fatalf("authors: %+v", authors.Entries)
	}
	if f := ereader.feed(ug.Links[0].Href, "acquisition"); len(f.Entries) != 2 {
		t.Fatalf("author's books: %+v", f.Entries)
	}
	series := ereader.feed(nav.entry("Series").Links[0].Href, "navigation")
	if len(series.Entries) != 1 || series.Entries[0].Title != "Earthsea" {
		t.Fatalf("series: %+v", series.Entries)
	}
	earthsea := ereader.feed(series.Entries[0].Links[0].Href, "acquisition")
	if len(earthsea.Entries) != 2 || earthsea.Entries[0].Title != "A Wizard of Earthsea" || earthsea.Entries[1].Title != "The Tombs of Atuan" {
		t.Fatalf("series order: %+v", earthsea.Entries)
	}

	// Search, through the OpenSearch description.
	resp, raw = ereader.get("GET", root.link("search"), nil)
	var osd struct {
		URL struct {
			Template string `xml:"template,attr"`
			Type     string `xml:"type,attr"`
		} `xml:"Url"`
	}
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/opensearchdescription+xml" || xml.Unmarshal(raw, &osd) != nil ||
		!strings.Contains(osd.URL.Template, "/opds/search?q={searchTerms}") {
		t.Fatalf("opensearch: %d %s", resp.StatusCode, raw)
	}
	found := ereader.feed(strings.Replace(osd.URL.Template, "{searchTerms}", "earthsea", 1), "acquisition")
	if len(found.Entries) != 2 {
		t.Fatalf("search: %+v", found.Entries)
	}
	if found = ereader.feed("/opds/search?q=hidden", "acquisition"); len(found.Entries) != 0 {
		t.Fatalf("search found a book bob may not see: %+v", found.Entries)
	}

	// Nothing of the other library, by any address.
	var secretPage itemPage
	getJSON(t, owner, "/api/v1/libraries/"+secretLib+"/books/all", &secretPage)
	hidden := owner.do("GET", "/api/v1/items/"+secretPage.Items[0]["id"].(string), nil, 200)
	hiddenFile := hidden["versions"].([]any)[0].(map[string]any)["files"].([]any)[0].(map[string]any)["id"].(string)
	for _, p := range []string{"/opds/libraries/" + secretLib, "/opds/libraries/" + secretLib + "/books",
		"/opds/files/" + hiddenFile + "/x.epub", "/opds/files/no-such-file/x.epub", "/opds/nothing"} {
		if resp, _ := ereader.get("GET", p, nil); resp.StatusCode != 404 {
			t.Fatalf("%s: %d", p, resp.StatusCode)
		}
	}
	// Without the right to download files, no acquisition links and no files.
	dl := map[string]any{"enabled": true, "usersCan": false, "childrenCan": false, "converted": true, "keepDays": 7, "maxCopiesPerUser": 20}
	owner.do("PUT", "/api/v1/admin/settings/downloads", dl, 200)
	if f := ereader.feed("/opds/series/"+strings.TrimPrefix(series.Entries[0].ID, "urn:muncher:opds:series:"), "acquisition"); f.Entries[0].link("http://opds-spec.org/acquisition") != nil {
		t.Fatal("acquisition link without the right to download")
	}
	if resp, _ := ereader.get("GET", acq.Href, nil); resp.StatusCode != 403 {
		t.Fatalf("download without the right: %d", resp.StatusCode)
	}
	dl["usersCan"] = true
	owner.do("PUT", "/api/v1/admin/settings/downloads", dl, 200)

	// An app password reaches nothing else.
	for _, h := range []map[string]string{{"Authorization": "Bearer " + pw}, {"Authorization": "Basic " + basic("bob", pw)}} {
		other := &reader{t: t, base: owner.base, hdr: h}
		if resp, _ := other.get("GET", "/api/v1/auth/me", nil); resp.StatusCode != 401 {
			t.Fatalf("API with an app password (%v): %d", h, resp.StatusCode)
		}
	}
	if resp, _ := (&reader{t: t, base: owner.base}).get("POST", "/api/v1/auth/login", map[string]any{"username": "bob", "password": pw}); resp.StatusCode != 401 {
		t.Fatalf("signing in with an app password: %d", resp.StatusCode)
	}
	st := owner.do("GET", "/api/v1/admin/settings/jellyfin", nil, 200)
	jf := &jfClient{t: t, base: "http://" + st["address"].(string), app: "Findroid", device: "Pixel", deviceID: "p1"}
	jf.do("POST", "/Users/AuthenticateByName", map[string]any{"Username": "bob", "Pw": pw}, 401)
	jf.token = pw
	jf.do("GET", "/Users/Me", nil, 401)
	if resp, _ := (&reader{t: t, base: jf.base, user: "bob", pass: pw}).get("GET", "/opds/", nil); resp.StatusCode == 200 {
		t.Fatal("OPDS on the Jellyfin port")
	}

	// Over a proxy nobody trusts, the visitor could be anywhere: refused.
	relayed := &reader{t: t, base: owner.base, user: "bob", pass: pw, hdr: map[string]string{"X-Forwarded-For": "203.0.113.9"}}
	if resp, _ := relayed.get("GET", "/opds/", nil); resp.StatusCode != 403 {
		t.Fatalf("OPDS relayed over HTTP: %d", resp.StatusCode)
	}

	// KOReader sync.
	ko := &reader{t: t, base: owner.base, hdr: map[string]string{"x-auth-user": "bob", "x-auth-key": md5Hex(pw),
		"Accept": "application/vnd.koreader.v1+json", "Content-Type": "application/json"}}
	if e := ko.kosync("POST", "/users/create", map[string]any{"username": "bob", "password": md5Hex(pw)}, 402); e["code"] != 2005.0 {
		t.Fatalf("register: %v", e)
	}
	if a := ko.kosync("GET", "/users/auth", nil, 200); a["authorized"] != "OK" {
		t.Fatalf("auth: %v", a)
	}
	wrong := &reader{t: t, base: owner.base, hdr: map[string]string{"x-auth-user": "bob", "x-auth-key": md5Hex("bobs long passphrase")}}
	if e := wrong.kosync("GET", "/users/auth", nil, 401); e["code"] != 2001.0 {
		t.Fatalf("account password as key: %v", e)
	}
	fh, _ := os.Open(wizard)
	doc, err := books.PartialMD5(fh)
	fh.Close()
	if err != nil {
		t.Fatal(err)
	}
	if e := ko.kosync("GET", "/syncs/progress/"+doc, nil, 200); len(e) != 0 {
		t.Fatalf("no place yet: %v", e)
	}
	put := ko.kosync("PUT", "/syncs/progress", map[string]any{"document": doc, "progress": "/body/DocFragment[2]/body/p[1]/text().5",
		"percentage": 0.6, "device": "Kobo Libra", "device_id": "K1"}, 200)
	if put["document"] != doc || put["timestamp"].(float64) < 1e9 {
		t.Fatalf("put: %v", put)
	}
	got := ko.kosync("GET", "/syncs/progress/"+doc, nil, 200)
	if got["progress"] != "/body/DocFragment[2]/body/p[1]/text().5" || got["percentage"] != 0.6 || got["device"] != "Kobo Libra" ||
		got["device_id"] != "K1" || got["document"] != doc {
		t.Fatalf("get: %v", got)
	}
	// The web reader is at the same chapter now.
	var wsID string
	var page itemPage
	getJSON(t, bob, "/api/v1/libraries/"+lib+"/books/all?limit=100", &page)
	for _, it := range page.Items {
		if it["title"] == "A Wizard of Earthsea" {
			wsID = it["id"].(string)
		}
	}
	ud := bob.do("GET", "/api/v1/items/"+wsID, nil, 200)["userData"].(map[string]any)
	if loc, _ := ud["locator"].(map[string]any); loc["spine"] != 1.0 {
		t.Fatalf("web reader's place: %v", ud)
	}
	// Reading on in the browser: KOReader is offered that place.
	bob.do("PUT", "/api/v1/items/"+wsID+"/reading", map[string]any{"locator": map[string]any{"spine": 0, "scroll": 0.5}}, 200)
	got = ko.kosync("GET", "/syncs/progress/"+doc, nil, 200)
	if got["progress"] != "/body/DocFragment[1]/body" || got["percentage"] != 0.25 || got["device"] != "Muncher" {
		t.Fatalf("web reader's place for KOReader: %v", got)
	}
	// A document that is not in the catalogue is kept as it is.
	ko.kosync("PUT", "/syncs/progress", map[string]any{"document": "0123456789abcdef0123456789abcdef", "progress": "17",
		"percentage": "0.3", "device": "KOReader"}, 200)
	if e := ko.kosync("GET", "/syncs/progress/0123456789abcdef0123456789abcdef", nil, 200); e["progress"] != "17" || e["percentage"] != 0.3 {
		t.Fatalf("other document: %v", e)
	}
	// A book bob may not see is not touched.
	fh, _ = os.Open(filepath.Join(secret, "Hidden Book.epub"))
	hiddenDoc, _ := books.PartialMD5(fh)
	fh.Close()
	ko.kosync("PUT", "/syncs/progress", map[string]any{"document": hiddenDoc, "progress": "/body/DocFragment[2]/body",
		"percentage": 1, "device": "KOReader"}, 200)
	if hud := owner.do("GET", "/api/v1/items/"+secretPage.Items[0]["id"].(string), nil, 200)["userData"].(map[string]any); hud["locator"] != nil {
		t.Fatalf("hidden book: %v", hud)
	}
	for _, bad := range []map[string]any{{"progress": "1", "percentage": 0.1, "device": "K"},
		{"document": "../x", "progress": "1", "percentage": 0.1, "device": "K"},
		{"document": doc, "percentage": 0.1, "device": "K"}} {
		resp, _ := ko.get("PUT", "/kosync/syncs/progress", bad)
		if resp.StatusCode != 403 {
			t.Fatalf("bad progress %v: %d", bad, resp.StatusCode)
		}
	}
	if resp, _ := (&reader{t: t, base: owner.base, hdr: map[string]string{"x-auth-user": "bob", "x-auth-key": md5Hex(pw),
		"X-Forwarded-For": "203.0.113.9"}}).get("GET", "/kosync/users/auth", nil); resp.StatusCode != 403 {
		t.Fatalf("KOSync relayed over HTTP: %d", resp.StatusCode)
	}

	// Revoking ends it; the activity log has both, and never the password.
	ownerPw := owner.do("POST", "/api/v1/me/app-passwords", map[string]any{"name": "KOReader", "password": "a good long phrase",
		"code": owner.recoveryCode()}, 201)["password"].(string)
	extra := bob.do("POST", "/api/v1/me/app-passwords", map[string]any{"name": "Old", "password": bobPass}, 201)
	owner.do("DELETE", "/api/v1/me/app-passwords/"+extra["appPassword"].(map[string]any)["id"].(string), nil, 404)
	bob.do("DELETE", "/api/v1/me/app-passwords/"+extra["appPassword"].(map[string]any)["id"].(string), nil, 204)
	if resp, _ := (&reader{t: t, base: owner.base, user: "bob", pass: extra["password"].(string)}).get("GET", "/opds/", nil); resp.StatusCode != 401 {
		t.Fatalf("revoked password: %d", resp.StatusCode)
	}
	acts := decodeList(t, owner, "/api/v1/admin/activity?limit=500")
	kinds := map[string]bool{}
	for _, a := range acts {
		kinds[a["kind"].(string)] = true
		if s := fmt.Sprint(a); strings.Contains(s, pw) || strings.Contains(s, md5Hex(pw)) {
			t.Fatalf("a password in the activity log: %v", a)
		}
	}
	if !kinds["auth.app_password_created"] || !kinds["auth.app_password_revoked"] {
		t.Fatalf("activity: %v", kinds)
	}
	noted := 0
	for _, a := range acts {
		if a["kind"] == "download.original" && strings.Contains(a["message"].(string), "(OPDS)") {
			noted++
		}
	}
	if noted != 1 {
		t.Fatalf("OPDS downloads noted %d times, want once", noted)
	}

	// The owner sees every library.
	if f := (&reader{t: t, base: owner.base, user: "owner", pass: ownerPw}).feed("/opds/", "navigation"); len(f.Entries) != 3 {
		t.Fatalf("owner's root: %+v", f.Entries)
	}

	// Guessing is limited (OPDS for the owner, KOSync for bob), but the right
	// password still passes from the same address.
	for range 5 {
		(&reader{t: t, base: owner.base, user: "owner", pass: "wrong"}).get("GET", "/opds/", nil)
	}
	if resp, _ := (&reader{t: t, base: owner.base, user: "owner", pass: "wrong"}).get("GET", "/opds/", nil); resp.StatusCode != 429 ||
		resp.Header.Get("Retry-After") == "" {
		t.Fatalf("OPDS guesser: %d", resp.StatusCode)
	}
	if resp, _ := (&reader{t: t, base: owner.base, user: "owner", pass: ownerPw}).get("GET", "/opds/", nil); resp.StatusCode != 200 {
		t.Fatalf("OPDS with the right password after guessing: %d", resp.StatusCode)
	}
	for range 5 {
		wrong.get("GET", "/kosync/users/auth", nil)
	}
	if resp, _ := wrong.get("GET", "/kosync/users/auth", nil); resp.StatusCode != 429 {
		t.Fatalf("KOSync guesser: %d", resp.StatusCode)
	}
	if a := ko.kosync("GET", "/users/auth", nil, 200); a["authorized"] != "OK" {
		t.Fatalf("KOSync with the right key after guessing: %v", a)
	}
	// Many requests at once (covers) all pass.
	var wg sync.WaitGroup
	codes := make(chan int, 30)
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, _ := ereader.get("GET", cover.Href, nil)
			codes <- resp.StatusCode
		}()
	}
	wg.Wait()
	close(codes)
	for c := range codes {
		if c != 200 {
			t.Fatalf("a cover among many at once: %d", c)
		}
	}

	// Admins see and revoke a person's app passwords, within the rules for
	// managing accounts.
	bobID := ""
	var users struct {
		Users []map[string]any `json:"users"`
	}
	getJSON(t, owner, "/api/v1/admin/users", &users)
	for _, u := range users.Users {
		if u["username"] == "bob" {
			bobID = u["id"].(string)
		}
	}
	second := bob.do("POST", "/api/v1/me/app-passwords", map[string]any{"name": "Phone", "password": bobPass}, 201)
	if l := decodeList(t, owner, "/api/v1/admin/users/"+bobID+"/app-passwords"); len(l) != 2 || strings.Contains(fmt.Sprint(l), pw) {
		t.Fatalf("admin's list: %v", l)
	}
	owner.do("DELETE", "/api/v1/admin/users/"+bobID+"/app-passwords/"+second["appPassword"].(map[string]any)["id"].(string), nil, 204)
	if resp, _ := (&reader{t: t, base: owner.base, user: "bob", pass: second["password"].(string)}).get("GET", "/opds/", nil); resp.StatusCode != 401 {
		t.Fatalf("revoked by an admin: %d", resp.StatusCode)
	}
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "ada", "password": "adas long passphrase", "role": "admin"}, 201)
	ada := signIn(t, owner, "ada", "adas long passphrase")
	ada.enable2FA("adas long passphrase")
	ada.do("GET", "/api/v1/admin/users/"+bobID+"/app-passwords", nil, 200)
	ownerID := owner.do("GET", "/api/v1/auth/me", nil, 200)["id"].(string)
	ada.do("GET", "/api/v1/admin/users/"+ownerID+"/app-passwords", nil, 403)
	ada.do("DELETE", "/api/v1/admin/users/"+ownerID+"/app-passwords/x", nil, 403)
	bob.do("GET", "/api/v1/admin/users/"+bobID+"/app-passwords", nil, 403)

	// A new account password ends the app passwords made under the old one:
	// changed by bob, or reset by an admin.
	bob.do("POST", "/api/v1/me/password", map[string]any{"currentPassword": bobPass, "newPassword": "bobs second passphrase"}, 204)
	if resp, _ := ereader.get("GET", "/opds/", nil); resp.StatusCode != 401 {
		t.Fatalf("app password after a password change: %d", resp.StatusCode)
	}
	if l := decodeList(t, bob, "/api/v1/me/app-passwords"); len(l) != 0 {
		t.Fatalf("left after a password change: %v", l)
	}
	third := bob.do("POST", "/api/v1/me/app-passwords", map[string]any{"name": "Kobo", "password": "bobs second passphrase"}, 201)
	owner.do("PATCH", "/api/v1/admin/users/"+bobID, map[string]any{"password": "bobs third passphrase"}, 200)
	if resp, _ := (&reader{t: t, base: owner.base, user: "bob", pass: third["password"].(string)}).get("GET", "/opds/", nil); resp.StatusCode != 401 {
		t.Fatalf("app password after a reset: %d", resp.StatusCode)
	}
}

// errCode is the code of an API error answer.
func errCode(e map[string]any) any {
	m, _ := e["error"].(map[string]any)
	return m["code"]
}

func basic(user, pass string) string {
	req, _ := http.NewRequest("GET", "/", nil)
	req.SetBasicAuth(user, pass)
	return strings.TrimPrefix(req.Header.Get("Authorization"), "Basic ")
}

// TestBookAppsBehindProxy: over plain HTTP only from the local network, as
// the trusted proxy tells it, unless the admin allows it.
func TestBookAppsBehindProxy(t *testing.T) {
	t.Setenv("MUNCHER_TRUSTED_PROXIES", "loopback")
	owner, _, stop := setUp(t)
	defer stop()
	pw := owner.do("POST", "/api/v1/me/app-passwords", map[string]any{"name": "Kobo", "password": "a good long phrase",
		"code": owner.recoveryCode()}, 201)["password"].(string)
	opds := func(visitor, proto string) int {
		h := map[string]string{}
		if visitor != "" {
			h["X-Forwarded-For"] = visitor
		}
		if proto != "" {
			h["X-Forwarded-Proto"] = proto
		}
		resp, _ := (&reader{t: t, base: owner.base, user: "owner", pass: pw, hdr: h}).get("GET", "/opds/", nil)
		return resp.StatusCode
	}
	kosync := func(visitor, proto string) int {
		h := map[string]string{"x-auth-user": "owner", "x-auth-key": md5Hex(pw), "X-Forwarded-For": visitor}
		if proto != "" {
			h["X-Forwarded-Proto"] = proto
		}
		resp, _ := (&reader{t: t, base: owner.base, hdr: h}).get("GET", "/kosync/users/auth", nil)
		return resp.StatusCode
	}
	for _, c := range []struct {
		visitor, proto string
		want           int
	}{
		{"203.0.113.9", "", 403},      // the internet over HTTP
		{"203.0.113.9", "https", 200}, // the internet over HTTPS
		{"192.168.1.40", "", 200},     // the local network over HTTP
		{"", "", 403},                 // the proxy did not say who it relays
	} {
		if got := opds(c.visitor, c.proto); got != c.want {
			t.Errorf("OPDS from %q over %q: %d, want %d", c.visitor, c.proto, got, c.want)
		}
		if c.visitor != "" {
			if got := kosync(c.visitor, c.proto); got != c.want {
				t.Errorf("KOSync from %q over %q: %d, want %d", c.visitor, c.proto, got, c.want)
			}
		}
	}
	if st := owner.do("GET", "/api/v1/admin/settings/books", nil, 200); st["allowHttp"] != false {
		t.Fatalf("allowed by default: %v", st)
	}
	owner.do("PUT", "/api/v1/admin/settings/books", map[string]any{"allowHttp": true}, 200)
	if got := opds("203.0.113.9", ""); got != 200 {
		t.Fatalf("allowed over HTTP: %d", got)
	}
	if got := kosync("203.0.113.9", ""); got != 200 {
		t.Fatalf("KOSync allowed over HTTP: %d", got)
	}
	acts := decodeList(t, owner, "/api/v1/admin/activity?limit=50")
	warned := false
	for _, a := range acts {
		warned = warned || (a["kind"] == "settings.books" && a["severity"] == "warn")
	}
	if !warned {
		t.Fatal("allowing HTTP is not in the activity log as a warning")
	}
}
