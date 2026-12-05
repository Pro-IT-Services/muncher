package app

import (
	"archive/zip"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muncher/internal/testmedia"
)

func zipFile(t *testing.T, p string, files [][2]string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for _, e := range files {
		fw, _ := w.Create(e[0])
		fw.Write([]byte(e[1]))
	}
	w.Close()
	f.Close()
}

// TestBooks: a book library with an EPUB, a comic, a PDF and audiobooks,
// read and listened to through the web API.
func TestBooks(t *testing.T) {
	testmedia.Require(t)
	t.Setenv("MUNCHER_TMDB_KEY", "")
	owner, _, stop := setUp(t)
	defer stop()
	media := t.TempDir()
	cover := tinyJPEG(t)

	// An EPUB in a Calibre-style folder, with its own cover and a series.
	zipFile(t, filepath.Join(media, "Ursula K. Le Guin", "A Wizard of Earthsea (7)", "A Wizard of Earthsea - Ursula K. Le Guin.epub"), [][2]string{
		{"mimetype", "application/epub+zip"},
		{"META-INF/container.xml", `<container><rootfiles><rootfile full-path="OPS/book.opf"/></rootfiles></container>`},
		{"OPS/book.opf", `<package version="2.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf">
<dc:title>A Wizard of Earthsea</dc:title><dc:creator opf:role="aut">Ursula K. Le Guin</dc:creator>
<dc:description>&lt;p&gt;A young wizard.&lt;/p&gt;</dc:description><dc:subject>Fantasy</dc:subject><dc:date>1968</dc:date>
<meta name="calibre:series" content="Earthsea"/><meta name="calibre:series_index" content="1"/><meta name="cover" content="cov"/></metadata>
<manifest><item id="cov" href="images/cover.jpg" media-type="image/jpeg"/><item id="c1" href="text/one.xhtml" media-type="application/xhtml+xml"/>
<item id="c2" href="text/two.xhtml" media-type="application/xhtml+xml"/><item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/></manifest>
<spine toc="ncx"><itemref idref="c1"/><itemref idref="c2"/></spine></package>`},
		{"OPS/toc.ncx", `<ncx><navMap><navPoint><navLabel><text>Warriors in the Mist</text></navLabel><content src="text/one.xhtml"/></navPoint>
<navPoint><navLabel><text>The Shadow</text></navLabel><content src="text/two.xhtml"/></navPoint></navMap></ncx>`},
		{"OPS/text/one.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>1</title></head><body><p>Gont.</p><script>alert(1)</script></body></html>`},
		{"OPS/text/two.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>2</title></head><body><p>Roke.</p></body></html>`},
		{"OPS/images/cover.jpg", string(cover)},
	})
	zipFile(t, filepath.Join(media, "Comics", "Saga 001 (2012).cbz"), [][2]string{{"p2.jpg", string(cover)}, {"p1.jpg", string(cover)}})
	os.WriteFile(filepath.Join(media, "Manuals", "Guide.pdf"), nil, 0o644)
	os.MkdirAll(filepath.Join(media, "Manuals"), 0o755)
	os.WriteFile(filepath.Join(media, "Manuals", "Guide.pdf"), []byte("%PDF-1.4\n<< /Title (The Guide) /Author (Jane Doe) >>\n%%EOF"), 0o644)
	// An audiobook in two parts with a narrator, and a single-file one with chapters.
	tags := map[string]string{"album": "Project Hail Mary", "album_artist": "Andy Weir", "composer": "Ray Porter", "genre": "Science Fiction"}
	testmedia.MakeAudio(t, filepath.Join(media, "Andy Weir", "Project Hail Mary", "01.mp3"), testmedia.AudioOptions{Seconds: 2, Tags: tags, Cover: true})
	testmedia.MakeAudio(t, filepath.Join(media, "Andy Weir", "Project Hail Mary", "02.mp3"), testmedia.AudioOptions{Seconds: 2, Hz: 330, Tags: tags})
	testmedia.MakeAudio(t, filepath.Join(media, "Andy Weir", "The Martian.m4b"), testmedia.AudioOptions{Seconds: 3, Hz: 500,
		Tags: map[string]string{"album": "The Martian", "artist": "Andy Weir"}, Chapters: []string{"Sol 6", "Sol 7", "Sol 8"}})

	lib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Books", "kind": "book", "paths": []string{media}}, 201)["id"].(string)
	waitIdle(t, owner)

	var page itemPage
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/books/all", &page)
	byTitle := map[string]map[string]any{}
	for _, it := range page.Items {
		byTitle[it["title"].(string)] = it
	}
	if page.Total != 5 || byTitle["A Wizard of Earthsea"] == nil || byTitle["The Guide"] == nil || byTitle["Saga 001"] == nil {
		t.Fatalf("books: %v", itemTitlesOf(page.Items))
	}
	for _, name := range []string{"A Wizard of Earthsea", "Saga 001", "Project Hail Mary"} {
		if byTitle[name]["posterId"] == nil {
			t.Errorf("%s has no cover", name)
			continue
		}
		if resp, _ := getBody(t, owner, "/api/v1/images/"+byTitle[name]["posterId"].(string)); resp.StatusCode != 200 {
			t.Errorf("cover of %s: %d", name, resp.StatusCode)
		}
	}
	page = itemPage{}
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/books/audiobooks", &page)
	if page.Total != 2 {
		t.Fatalf("audiobooks: %v", itemTitlesOf(page.Items))
	}
	var people struct {
		Items []map[string]any `json:"items"`
	}
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/books/authors", &people)
	names := []string{}
	for _, p := range people.Items {
		names = append(names, p["name"].(string))
	}
	if strings.Join(names, ",") != "Andy Weir,Jane Doe,Ursula K. Le Guin" {
		t.Fatalf("authors: %v", names)
	}
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/books/narrators", &people)
	if len(people.Items) != 1 || people.Items[0]["name"] != "Ray Porter" {
		t.Fatalf("narrators: %v", people.Items)
	}
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/books/series", &people)
	if len(people.Items) != 1 || people.Items[0]["title"] != "Earthsea" {
		t.Fatalf("series: %v", people.Items)
	}

	// The EPUB's details.
	ws := byTitle["A Wizard of Earthsea"]["id"].(string)
	detail := owner.do("GET", "/api/v1/items/"+ws, nil, 200)
	if detail["kind"] != "book" || detail["overview"] != "A young wizard." || detail["year"] != 1968.0 ||
		len(detail["collections"].([]any)) != 1 || len(detail["genres"].([]any)) != 1 {
		t.Fatalf("book detail: %v", detail)
	}
	crew := detail["crew"].([]any)
	if len(crew) != 1 || crew[0].(map[string]any)["role"] != "author" {
		t.Fatalf("book credits: %v", crew)
	}
	fileID := detail["versions"].([]any)[0].(map[string]any)["files"].([]any)[0].(map[string]any)["id"].(string)

	// Reading: pages come sandboxed, with the reader's style and no script.
	rd := owner.do("POST", "/api/v1/files/"+fileID+"/read", map[string]any{}, 200)
	spine := rd["spine"].([]any)
	if rd["format"] != "epub" || len(spine) != 2 || len(rd["toc"].([]any)) != 2 || rd["locator"] != nil {
		t.Fatalf("open: %v", rd)
	}
	base := rd["base"].(string)
	anon := &client{t: t, base: owner.base, http: &http.Client{}}
	resp, body := getBody(t, anon, base+spine[0].(string)+"?theme=sepia&size=120")
	csp := resp.Header.Get("Content-Security-Policy")
	if resp.StatusCode != 200 || !strings.Contains(string(body), "Gont.") || !strings.Contains(string(body), "__reader.css?theme=sepia&amp;size=120") ||
		!strings.Contains(csp, "sandbox") || strings.Contains(csp, "allow-scripts") || strings.Contains(csp, "script-src") ||
		resp.Header.Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatalf("page: %d %s %q %s", resp.StatusCode, csp, resp.Header.Get("X-Frame-Options"), body)
	}
	if resp, body = getBody(t, anon, base+"__reader.css?theme=sepia&size=120"); resp.StatusCode != 200 || !strings.Contains(string(body), "#f4ecd8") ||
		!strings.Contains(string(body), "120%") {
		t.Fatalf("reader css: %d %s", resp.StatusCode, body)
	}
	if resp, _ = getBody(t, anon, base+"OPS/images/cover.jpg"); resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("picture in a page: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	for _, bad := range []string{"../../etc/passwd", "OPS/missing.xhtml"} {
		if resp, _ = getBody(t, anon, base+bad); resp.StatusCode != 404 {
			t.Fatalf("%s: %d", bad, resp.StatusCode)
		}
	}
	if resp, _ = getBody(t, anon, strings.Replace(base, "/read/", "/read/x", 1)+spine[0].(string)); resp.StatusCode != 404 {
		t.Fatalf("tampered token: %d", resp.StatusCode)
	}
	owner.do("PUT", "/api/v1/items/"+ws+"/reading", map[string]any{"locator": map[string]any{"spine": 1}}, 200)
	if rd = owner.do("POST", "/api/v1/files/"+fileID+"/read", map[string]any{}, 200); rd["locator"].(map[string]any)["spine"] != 1.0 {
		t.Fatalf("locator: %v", rd["locator"])
	}
	if r := owner.do("PUT", "/api/v1/items/"+ws+"/reading", map[string]any{"locator": map[string]any{"spine": 1}, "finished": true}, 200); r["finished"] != true {
		t.Fatalf("finished: %v", r)
	}
	if ud := owner.do("GET", "/api/v1/items/"+ws, nil, 200)["userData"].(map[string]any); ud["played"] != true || ud["playCount"] != 1.0 {
		t.Fatalf("user data after finishing: %v", ud)
	}
	owner.do("PUT", "/api/v1/items/"+ws+"/reading", map[string]any{"locator": strings.Repeat("x", 3000)}, 400)

	// A reading address ends with the sign-in that opened it.
	other := signIn(t, owner, "owner", "a good long phrase")
	ord := other.do("POST", "/api/v1/files/"+fileID+"/read", map[string]any{}, 200)
	if resp, _ = getBody(t, anon, ord["base"].(string)+spine[0].(string)); resp.StatusCode != 200 {
		t.Fatalf("second sign-in's page: %d", resp.StatusCode)
	}
	other.do("POST", "/api/v1/auth/logout", map[string]any{}, 204)
	if resp, _ = getBody(t, anon, ord["base"].(string)+spine[0].(string)); resp.StatusCode != 404 {
		t.Fatalf("page after signing out: %d", resp.StatusCode)
	}

	// A comic's pages, in page order; a PDF as it is.
	saga := owner.do("GET", "/api/v1/items/"+byTitle["Saga 001"]["id"].(string), nil, 200)
	sagaFile := saga["versions"].([]any)[0].(map[string]any)["files"].([]any)[0].(map[string]any)["id"].(string)
	rd = owner.do("POST", "/api/v1/files/"+sagaFile+"/read", map[string]any{}, 200)
	if rd["format"] != "cbz" || rd["pages"] != 2.0 {
		t.Fatalf("comic: %v", rd)
	}
	if resp, _ = getBody(t, anon, rd["base"].(string)+"page/1"); resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("comic page: %d", resp.StatusCode)
	}
	if resp, _ = getBody(t, anon, rd["base"].(string)+"page/2"); resp.StatusCode != 404 {
		t.Fatalf("page past the end: %d", resp.StatusCode)
	}
	guide := owner.do("GET", "/api/v1/items/"+byTitle["The Guide"]["id"].(string), nil, 200)
	guideFile := guide["versions"].([]any)[0].(map[string]any)["files"].([]any)[0].(map[string]any)["id"].(string)
	rd = owner.do("POST", "/api/v1/files/"+guideFile+"/read", map[string]any{}, 200)
	if resp, body = getBody(t, anon, rd["base"].(string)+"file"); resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/pdf" ||
		!strings.HasPrefix(string(body), "%PDF") {
		t.Fatalf("pdf: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	// Audiobooks: parts end to end, chapters, resume and finishing.
	phm := byTitle["Project Hail Mary"]["id"].(string)
	ab := owner.do("GET", "/api/v1/items/"+phm+"/audiobook", nil, 200)
	parts := ab["parts"].([]any)
	if len(parts) != 2 || parts[1].(map[string]any)["startMs"].(float64) < 1900 || ab["durationMs"].(float64) < 3900 ||
		len(ab["chapters"].([]any)) != 2 {
		t.Fatalf("audiobook: %v", ab)
	}
	if d := owner.do("GET", "/api/v1/items/"+phm, nil, 200); len(d["crew"].([]any)) != 2 {
		t.Fatalf("author and narrator: %v", d["crew"])
	}
	martian := owner.do("GET", "/api/v1/items/"+byTitle["The Martian"]["id"].(string)+"/audiobook", nil, 200)
	chs := martian["chapters"].([]any)
	if len(chs) != 3 || chs[1].(map[string]any)["title"] != "Sol 7" {
		t.Fatalf("m4b chapters: %v", chs)
	}
	owner.do("POST", "/api/v1/items/"+phm+"/progress", map[string]any{"positionMs": 2500}, 200)
	if ab = owner.do("GET", "/api/v1/items/"+phm+"/audiobook", nil, 200); ab["positionMs"] != 0.0 {
		t.Fatalf("positions under half a minute are not kept: %v", ab["positionMs"])
	}
	// Near the end (the last twentieth of this short book) it is finished.
	owner.do("POST", "/api/v1/items/"+phm+"/progress", map[string]any{"positionMs": ab["durationMs"].(float64) - 100}, 200)
	if ab = owner.do("GET", "/api/v1/items/"+phm+"/audiobook", nil, 200); ab["finished"] != true {
		t.Fatalf("not finished at the end: %v", ab)
	}

	// Someone without the library sees none of it, and old reading addresses stop working.
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "bob", "password": "bobs long passphrase",
		"allLibraries": false, "libraryIds": []string{}}, 201)
	bob := signIn(t, owner, "bob", "bobs long passphrase")
	bob.do("POST", "/api/v1/files/"+fileID+"/read", map[string]any{}, 404)
	bob.do("GET", "/api/v1/items/"+phm+"/audiobook", nil, 404)
	bob.do("PUT", "/api/v1/items/"+ws+"/reading", map[string]any{"locator": 1}, 404)

	// Nor once two-factor sign-in is required of the reader.
	carolID := owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "carol", "password": "carols long passphrase"}, 201)["id"].(string)
	carol := signIn(t, owner, "carol", "carols long passphrase")
	crd := carol.do("POST", "/api/v1/files/"+fileID+"/read", map[string]any{}, 200)
	if resp, _ = getBody(t, anon, crd["base"].(string)+spine[0].(string)); resp.StatusCode != 200 {
		t.Fatalf("carol's page: %d", resp.StatusCode)
	}
	owner.do("PUT", "/api/v1/admin/users/"+carolID+"/rights", map[string]any{"requireTwoFactor": true}, 200)
	if resp, _ = getBody(t, anon, crd["base"].(string)+spine[0].(string)); resp.StatusCode != 404 {
		t.Fatalf("carol's page once two-factor sign-in is required: %d", resp.StatusCode)
	}
}
