package books

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// MakeZip builds an archive from name → content, in the order given.
func makeZip(t *testing.T, files [][2]string) *zip.Reader {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range files {
		fw, err := w.Create(f[0])
		if err != nil {
			t.Fatal(err)
		}
		fw.Write([]byte(f[1]))
	}
	w.Close()
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return z
}

const containerXML = `<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container" version="1.0">
<rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`

const opf3 = `<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
  <dc:title>The Left Hand of Darkness</dc:title>
  <dc:creator id="c1">Ursula K. Le Guin</dc:creator>
  <meta refines="#c1" property="role">aut</meta>
  <dc:creator id="c2">Some Narrator</dc:creator>
  <meta refines="#c2" property="role">nrt</meta>
  <dc:description>&lt;p&gt;A &lt;b&gt;classic&lt;/b&gt; of science fiction.&lt;/p&gt;</dc:description>
  <dc:language>EN</dc:language>
  <dc:date>1969-03-01T00:00:00Z</dc:date>
  <dc:subject>Science Fiction</dc:subject>
  <dc:identifier id="id">urn:isbn:978-0-441-47812-5</dc:identifier>
  <meta property="belongs-to-collection" id="s">Hainish Cycle</meta>
  <meta refines="#s" property="group-position">4</meta>
</metadata>
<manifest>
  <item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>
  <item id="c" href="images/cover%20art.jpg" media-type="image/jpeg" properties="cover-image"/>
  <item id="ch1" href="text/ch1.xhtml" media-type="application/xhtml+xml"/>
  <item id="ch2" href="text/ch2.xhtml" media-type="application/xhtml+xml"/>
</manifest>
<spine><itemref idref="ch1"/><itemref idref="ch2"/></spine>
</package>`

const nav = `<html xmlns:epub="http://www.idpf.org/2007/ops"><body><nav epub:type="toc"><ol>
<li><a href="text/ch1.xhtml">A Parade in Erhenrang</a></li><li><a href="text/ch2.xhtml#s2">The Place Inside the Blizzard</a></li>
</ol></nav></body></html>`

func TestEPUB3(t *testing.T) {
	z := makeZip(t, [][2]string{
		{"mimetype", "application/epub+zip"}, {"META-INF/container.xml", containerXML}, {"OEBPS/content.opf", opf3},
		{"OEBPS/nav.xhtml", nav}, {"OEBPS/text/ch1.xhtml", "<html/>"}, {"OEBPS/text/ch2.xhtml", "<html/>"},
		{"OEBPS/images/cover art.jpg", "jpg"},
	})
	e, err := OpenEPUB(z)
	if err != nil {
		t.Fatal(err)
	}
	if e.Title != "The Left Hand of Darkness" || !reflect.DeepEqual(e.Authors, []string{"Ursula K. Le Guin"}) ||
		!reflect.DeepEqual(e.Narrators, []string{"Some Narrator"}) || e.Description != "A classic of science fiction." ||
		e.Language != "en" || e.Date != "1969-03-01" || e.Year() != 1969 || e.ISBN != "9780441478125" ||
		e.Series != "Hainish Cycle" || e.SeriesIndex != 4 || e.Cover != "OEBPS/images/cover art.jpg" {
		t.Fatalf("meta: %+v", e.Meta)
	}
	if len(e.Spine) != 2 || e.Spine[1].Href != "OEBPS/text/ch2.xhtml" {
		t.Fatalf("spine: %+v", e.Spine)
	}
	if len(e.TOC) != 2 || e.TOC[1].Title != "The Place Inside the Blizzard" || e.TOC[1].Href != "OEBPS/text/ch2.xhtml#s2" {
		t.Fatalf("toc: %+v", e.TOC)
	}
}

func TestEPUB2AndCalibre(t *testing.T) {
	opf2 := `<package version="2.0" xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf">
<dc:title>Dune</dc:title><dc:creator opf:role="aut">Frank Herbert</dc:creator><dc:creator opf:role="edt">An Editor</dc:creator>
<meta name="calibre:series" content="Dune"/><meta name="calibre:series_index" content="1.0"/><meta name="cover" content="cov"/>
<dc:identifier opf:scheme="ISBN">0441013597</dc:identifier></metadata>
<manifest><item id="cov" href="cover.jpeg" media-type="image/jpeg"/><item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>
<item id="t" href="t.html" media-type="application/xhtml+xml"/></manifest><spine toc="ncx"><itemref idref="t"/></spine></package>`
	ncx := `<ncx><navMap><navPoint><navLabel><text>Book One</text></navLabel><content src="t.html"/>
<navPoint><navLabel><text>Chapter 1</text></navLabel><content src="t.html#c1"/></navPoint></navPoint></navMap></ncx>`
	z := makeZip(t, [][2]string{{"META-INF/container.xml", `<container><rootfiles><rootfile full-path="content.opf"/></rootfiles></container>`},
		{"content.opf", opf2}, {"toc.ncx", ncx}, {"t.html", "x"}, {"cover.jpeg", "x"}})
	e, err := OpenEPUB(z)
	if err != nil {
		t.Fatal(err)
	}
	if e.Title != "Dune" || len(e.Authors) != 1 || e.Series != "Dune" || e.SeriesIndex != 1 || e.Cover != "cover.jpeg" || e.ISBN != "0441013597" {
		t.Fatalf("epub 2: %+v", e)
	}
	if len(e.TOC) != 2 || e.TOC[1].Level != 1 || e.TOC[1].Href != "t.html#c1" {
		t.Fatalf("ncx: %+v", e.TOC)
	}
	// A broken archive is not a book.
	if _, err := OpenEPUB(makeZip(t, [][2]string{{"x.txt", "x"}})); err == nil {
		t.Fatal("no container accepted")
	}
}

func TestComic(t *testing.T) {
	info := `<ComicInfo><Series>Saga</Series><Number>12</Number><Writer>Brian K. Vaughan</Writer><Penciller>Fiona Staples</Penciller>
<Year>2013</Year><Month>4</Month><Day>3</Day><Summary>War.</Summary><Genre>Fantasy, Space Opera</Genre></ComicInfo>`
	z := makeZip(t, [][2]string{{"p10.jpg", ""}, {"p2.jpg", ""}, {"__MACOSX/._p1.jpg", ""}, {"p1.png", ""}, {"ComicInfo.xml", info}})
	c, err := OpenComic(z)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.Pages, []string{"p1.png", "p2.jpg", "p10.jpg"}) {
		t.Fatalf("pages: %v", c.Pages)
	}
	if c.Title != "Saga 12" || c.Series != "Saga" || c.SeriesIndex != 12 || len(c.Authors) != 2 || c.Date != "2013-04-03" || len(c.Subjects) != 2 {
		t.Fatalf("comic info: %+v", c.Meta)
	}
	if m := ComicFromName("Saga 012 (2013)"); m.Series != "Saga" || m.SeriesIndex != 12 || m.Date != "2013" {
		t.Fatalf("comic name: %+v", m)
	}
}

func TestPDF(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.pdf")
	os.WriteFile(p, []byte("%PDF-1.4\n1 0 obj << /Title (A \\(Short\\) Guide) /Author (Jane Doe; John Roe) >> endobj\n"+
		"2 0 obj << /Title (\xfe\xff\x00H\x00i) >> endobj\n%%EOF"), 0o644)
	m := PDFMeta(p)
	if m.Title != "A (Short) Guide" || !reflect.DeepEqual(m.Authors, []string{"Jane Doe", "John Roe"}) {
		t.Fatalf("pdf: %+v", m)
	}
	if pdfString([]byte("\xfe\xff\x00H\x00i")) != "Hi" {
		t.Fatal("utf-16")
	}
}

func TestAudioMeta(t *testing.T) {
	m, part := AudioMeta(map[string]string{"album": "Project Hail Mary", "title": "Chapter 3", "album_artist": "Andy Weir",
		"composer": "Ray Porter", "date": "2021", "genre": "Science Fiction", "MVNM": "Standalone", "MVIN": "1",
		"description": "A lone astronaut."})
	if m.Title != "Project Hail Mary" || part != "Chapter 3" || m.Authors[0] != "Andy Weir" || m.Narrators[0] != "Ray Porter" ||
		m.Year() != 2021 || m.Series != "Standalone" || m.SeriesIndex != 1 || m.Description != "A lone astronaut." {
		t.Fatalf("audio meta: %+v", m)
	}
}

func TestFromPath(t *testing.T) {
	cases := []struct {
		rel   string
		audio bool
		want  Meta
	}{
		{"Andy Weir/Project Hail Mary/01.mp3", true, Meta{Title: "Project Hail Mary", Authors: []string{"Andy Weir"}}},
		{"Andy Weir/Project Hail Mary/CD2/01.mp3", true, Meta{Title: "Project Hail Mary", Authors: []string{"Andy Weir"}}},
		{"Brandon Sanderson/Mistborn/02 - The Well of Ascension (2007)/p1.m4b", true,
			Meta{Title: "The Well of Ascension", Authors: []string{"Brandon Sanderson"}, Series: "Mistborn", SeriesIndex: 2, Date: "2007"}},
		{"Frank Herbert/Dune (12)/Dune - Frank Herbert.epub", false, Meta{Title: "Dune", Authors: []string{"Frank Herbert"}}},
		{"Ursula K. Le Guin - A Wizard of Earthsea.epub", false, Meta{Title: "A Wizard of Earthsea", Authors: []string{"Ursula K. Le Guin"}}},
		{"Terry Pratchett/Discworld/03. Equal Rites.epub", false,
			Meta{Title: "Equal Rites", Authors: []string{"Terry Pratchett"}, Series: "Discworld", SeriesIndex: 3}},
	}
	for _, c := range cases {
		if got := FromPath(c.rel, c.audio); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got  %+v\n want %+v", c.rel, got, c.want)
		}
	}
	if m := Merge(Meta{Title: "Dune"}, Meta{Title: "x", Authors: []string{"F"}, Series: "S", SeriesIndex: 2}); m.Title != "Dune" ||
		m.Authors[0] != "F" || m.Series != "S" {
		t.Fatalf("merge: %+v", m)
	}
	if Format("A.EPUB") != "epub" || Format("a.cbz") != "cbz" || Format("a.mobi") != "" {
		t.Fatal("format")
	}
}
