package library

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"muncher/internal/domain"
	"muncher/internal/probe"
	"muncher/internal/testmedia"
)

// writeZip writes an archive of name → content.
func writeZip(t *testing.T, p string, files [][2]string) {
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

// TestEPUB writes a minimal EPUB 3 book.
func testEPUB(t *testing.T, p, title, author string) {
	writeZip(t, p, [][2]string{
		{"mimetype", "application/epub+zip"},
		{"META-INF/container.xml", `<container><rootfiles><rootfile full-path="OPS/book.opf"/></rootfiles></container>`},
		{"OPS/book.opf", `<package version="3.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>` + title +
			`</dc:title><dc:creator>` + author + `</dc:creator><dc:description>About it.</dc:description></metadata>
<manifest><item id="a" href="a.xhtml" media-type="application/xhtml+xml"/><item id="b" href="b.xhtml" media-type="application/xhtml+xml"/>
<item id="c" href="cover.jpg" media-type="image/jpeg" properties="cover-image"/></manifest>
<spine><itemref idref="a"/><itemref idref="b"/></spine></package>`},
		{"OPS/a.xhtml", "<html><body><p>One</p></body></html>"}, {"OPS/b.xhtml", "<html><body><p>Two</p></body></html>"},
		{"OPS/cover.jpg", "jpeg"},
	})
}

func TestBookLibraryScan(t *testing.T) {
	testmedia.Require(t)
	e := newEnv(t, domain.LibraryBooks)
	path, err := probe.Find("")
	if err != nil {
		t.Fatal(err)
	}
	e.sc.Prober = probe.New(path)
	root := e.root
	phm := map[string]string{"album": "Project Hail Mary", "album_artist": "Andy Weir", "composer": "Ray Porter"}
	// Parts named so that name order and disc folders matter.
	testmedia.MakeAudio(t, filepath.Join(root, "Andy Weir", "Project Hail Mary", "CD2", "01.mp3"), testmedia.AudioOptions{Seconds: 1, Tags: phm})
	testmedia.MakeAudio(t, filepath.Join(root, "Andy Weir", "Project Hail Mary", "CD1", "10.mp3"), testmedia.AudioOptions{Seconds: 1, Hz: 300, Tags: phm})
	testmedia.MakeAudio(t, filepath.Join(root, "Andy Weir", "Project Hail Mary", "CD1", "2.mp3"), testmedia.AudioOptions{Seconds: 1, Hz: 350, Tags: phm})
	testmedia.MakeAudio(t, filepath.Join(root, "Andy Weir", "The Martian.m4b"), testmedia.AudioOptions{Seconds: 2, Hz: 500})
	testEPUB(t, filepath.Join(root, "Ursula K. Le Guin", "The Left Hand of Darkness.epub"), "The Left Hand of Darkness", "Ursula K. Le Guin")
	os.WriteFile(filepath.Join(root, "Ursula K. Le Guin", "The Left Hand of Darkness.pdf"),
		[]byte("%PDF-1.4\n<< /Title (The Left Hand of Darkness) /Author (Ursula K. Le Guin) >>\n%%EOF"), 0o644)
	writeZip(t, filepath.Join(root, "Comics", "Saga 001 (2012).cbz"), [][2]string{{"02.jpg", "x"}, {"01.jpg", "x"}})
	os.WriteFile(filepath.Join(root, "Comics", "Old.cbr"), []byte("Rar!"), 0o644)
	os.WriteFile(filepath.Join(root, "notes.txt"), []byte("not a book"), 0o644)

	r := e.scan()
	if r.Found != 8 || r.Added != 8 || r.ProbeErrors != 0 {
		t.Fatalf("scan: %+v", r)
	}
	all := e.query(domain.ItemQuery{LibraryIDs: []string{e.lib.ID}, TopLevel: true})
	byTitle := map[string]*domain.Item{}
	for _, it := range all {
		byTitle[it.Title] = it
	}
	if len(all) != 5 {
		t.Fatalf("books: %v", itemTitles(all))
	}
	phmItem := byTitle["Project Hail Mary"]
	if phmItem == nil || phmItem.Kind != domain.ItemAudiobook || phmItem.RuntimeMs == nil || *phmItem.RuntimeMs < 2900 {
		t.Fatalf("audiobook runtime: %d", *phmItem.RuntimeMs)
	}
	vs := e.versions(phmItem.ID)
	if len(vs) != 1 {
		t.Fatalf("audiobook versions: %d", len(vs))
	}
	parts := e.files(vs[0].ID)
	want := []string{"CD1/2.mp3", "CD1/10.mp3", "CD2/01.mp3"}
	for i, f := range parts {
		if f.PartIndex != i+1 || filepath.ToSlash(f.Path) != filepath.ToSlash(filepath.Join(root, "Andy Weir", "Project Hail Mary", want[i])) {
			t.Fatalf("part %d: %d %s", i, f.PartIndex, f.Path)
		}
	}
	if m := byTitle["The Martian"]; m == nil || m.Kind != domain.ItemAudiobook {
		t.Fatalf("m4b book: %v", itemTitles(all))
	}
	lh := byTitle["The Left Hand of Darkness"]
	if lh == nil || lh.Kind != domain.ItemBook {
		t.Fatalf("ebook: %v", itemTitles(all))
	}
	formats := map[string]bool{}
	for _, v := range e.versions(lh.ID) {
		formats[v.Label] = true
		f := e.files(v.ID)[0]
		var info DocInfo
		json.Unmarshal([]byte(f.Probe), &info)
		if v.Label == "EPUB" && info.Pages != 2 {
			t.Fatalf("epub info: %+v", info)
		}
	}
	if !formats["EPUB"] || !formats["PDF"] || len(formats) != 2 {
		t.Fatalf("one book, two formats: %v", formats)
	}
	saga := byTitle["Saga 001"]
	if saga == nil || saga.Year == nil || *saga.Year != 2012 {
		t.Fatalf("comic: %+v", saga)
	}
	old := byTitle["Old"]
	if old == nil {
		t.Fatalf("cbr: %v", itemTitles(all))
	}
	if f := e.files(e.versions(old.ID)[0].ID)[0]; f.ProbeError == "" {
		t.Fatal("a CBR should say it cannot be read in the browser")
	}

	// A new part joins its book in order; nothing is probed twice.
	testmedia.MakeAudio(t, filepath.Join(root, "Andy Weir", "Project Hail Mary", "CD1", "1.mp3"), testmedia.AudioOptions{Seconds: 1, Hz: 250, Tags: phm})
	if r = e.scan(); r.Added != 1 || r.Probed != 1 {
		t.Fatalf("rescan: %+v", r)
	}
	parts = e.files(vs[0].ID)
	if len(parts) != 4 || filepath.Base(parts[0].Path) != "1.mp3" || parts[0].PartIndex != 1 || parts[3].PartIndex != 4 {
		t.Fatalf("parts after adding one: %v", parts)
	}
}
