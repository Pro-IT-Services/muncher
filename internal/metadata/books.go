package metadata

import (
	"context"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"muncher/internal/books"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library"
	"muncher/internal/library/naming"
	"muncher/internal/music"
	"muncher/internal/probe"
)

// Book metadata comes from the books themselves: the EPUB's package
// document, ComicInfo.xml, a PDF's document information or an audiobook's
// tags, then what a book manager left next to the files (Calibre's
// metadata.opf, Audiobookshelf's desc.txt and reader.txt), then folder and
// file names. Covers come from the folder, else from inside the book.

// BookCoverURL stands for the cover inside an EPUB or the first page of a
// comic; the image cache takes it out of the archive when first shown.
func BookCoverURL(fileID string) string { return "bookcover:" + fileID }

// formatRank prefers the formats that describe themselves best.
var formatRank = map[string]int{"epub": 0, "cbz": 1, "pdf": 2, "cbr": 3}

// bookFiles lists a book's present files, the best described first.
func (r *Refresher) bookFiles(ctx context.Context, it *domain.Item) ([]*domain.MediaFile, error) {
	versions, err := r.Store.Media().ListVersions(ctx, it.ID)
	if err != nil {
		return nil, err
	}
	var out []*domain.MediaFile
	for _, v := range versions {
		files, err := r.Store.Media().ListFilesByVersion(ctx, v.ID)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if f.MissingSince == nil {
				out = append(out, f)
			}
		}
	}
	if it.Kind == domain.ItemBook {
		rank := func(f *domain.MediaFile) int {
			if n, ok := formatRank[books.Format(f.Path)]; ok {
				return n
			}
			return 9
		}
		for i := 1; i < len(out); i++ {
			for j := i; j > 0 && rank(out[j]) < rank(out[j-1]); j-- {
				out[j], out[j-1] = out[j-1], out[j]
			}
		}
	}
	return out, nil
}

// readSidecar reads a small regular file next to a book. It refuses links
// (a sidecar must not lead outside the library), FIFOs, devices and files
// over limit, and never buffers more than limit+1 bytes.
func readSidecar(p string, limit int64) ([]byte, bool) {
	lst, err := os.Lstat(p)
	if err != nil || !lst.Mode().IsRegular() || lst.Size() > limit {
		return nil, false
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !os.SameFile(lst, st) || !st.Mode().IsRegular() || st.Size() > limit {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, false
	}
	return b, true
}

// readText reads a small text file next to a book ("" when there is none).
func readText(dir, name string) string {
	b, ok := readSidecar(filepath.Join(dir, name), 256<<10)
	if !ok {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// sidecar reads what book managers keep in the book's own folder.
func sidecar(dir string) books.Meta {
	var m books.Meta
	if b, ok := readSidecar(filepath.Join(dir, "metadata.opf"), 4<<20); ok {
		if e, err := books.ParseOPF(b, ""); err == nil {
			m = e.Meta
		}
	}
	if d := readText(dir, "desc.txt"); d != "" && m.Description == "" {
		m.Description = d
	}
	if n := readText(dir, "reader.txt"); n != "" && len(m.Narrators) == 0 {
		for _, x := range strings.Split(n, ",") {
			if x = strings.TrimSpace(x); x != "" {
				m.Narrators = append(m.Narrators, x)
			}
		}
	}
	return m
}

// mergeMeta fills a's gaps from b.
func mergeMeta(a, b books.Meta) books.Meta {
	if a.Title == "" {
		a.Title = b.Title
	}
	if len(a.Authors) == 0 {
		a.Authors = b.Authors
	}
	if len(a.Narrators) == 0 {
		a.Narrators = b.Narrators
	}
	if a.Description == "" {
		a.Description = b.Description
	}
	if a.Publisher == "" {
		a.Publisher = b.Publisher
	}
	if a.Language == "" {
		a.Language = b.Language
	}
	if a.Date == "" {
		a.Date = b.Date
	}
	if len(a.Subjects) == 0 {
		a.Subjects = b.Subjects
	}
	if a.ISBN == "" {
		a.ISBN = b.ISBN
	}
	if a.Series == "" {
		a.Series, a.SeriesIndex = b.Series, b.SeriesIndex
	}
	return a
}

// ownFolder reports whether a book has its folder to itself: audiobooks,
// Calibre's "Title (123)" folders, and folders holding only this book.
func ownFolder(it *domain.Item, file string) bool {
	if it.Kind == domain.ItemAudiobook && !strings.EqualFold(filepath.Ext(file), ".m4b") {
		return true
	}
	dir := filepath.Dir(file)
	if _, err := os.Stat(filepath.Join(dir, "metadata.opf")); err == nil {
		return true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	stem := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || naming.IsSubtitle(n) {
			continue
		}
		if (books.Format(n) != "" || naming.IsAudio(n)) && strings.TrimSuffix(n, filepath.Ext(n)) != stem {
			return false
		}
	}
	return true
}

func (r *Refresher) refreshBook(ctx context.Context, it *domain.Item, opt Options) error {
	files, err := r.bookFiles(ctx, it)
	if err != nil {
		return err
	}
	var m books.Meta
	var local, embedded []ImageMeta
	if len(files) > 0 {
		f := files[0]
		// Local files are read only from the book's real place, checked to
		// lie inside its library: a symlinked book or folder must not make the
		// overview or cover come from elsewhere.
		real, rerr := library.ResolveFile(ctx, r.Store, f)
		dir := filepath.Dir(real)
		if it.Kind == domain.ItemAudiobook && !strings.EqualFold(filepath.Ext(f.Path), ".m4b") {
			// The book's folder is above any "CD1" folder.
			if d := books.BookDir(filepath.ToSlash(real)); d != "" {
				dir = filepath.FromSlash(d)
			}
		}
		own := rerr == nil && ownFolder(it, f.Path)
		if own {
			if lib, err := r.Store.Libraries().Get(ctx, it.LibraryID); err != nil || rootOf(resolvedRoots(lib.Paths), dir) == "" {
				own = false
			}
		}
		if own {
			m = sidecar(dir)
		}
		if format := books.Format(f.Path); format != "" && rerr == nil {
			fm, info := library.ReadDoc(real, format)
			m = mergeMeta(m, fm)
			if info.Error == "" && (format == "epub" || format == "cbz") {
				embedded = []ImageMeta{{Kind: domain.ImagePoster, URL: BookCoverURL(f.ID), Provider: domain.ProviderEmbedded}}
			}
		} else if res, err := probe.Parse([]byte(f.Probe), filepath.Ext(f.Path)); err == nil {
			am, _ := books.AudioMeta(res.Tags)
			m = mergeMeta(m, am)
			for _, s := range res.Streams {
				if s.Kind == "attachment" && (s.Codec == "mjpeg" || s.Codec == "png") {
					embedded = []ImageMeta{{Kind: domain.ImagePoster, URL: EmbeddedURL(f.ID), Provider: domain.ProviderEmbedded}}
					break
				}
			}
		}
		// Pictures in the folder: the folder's own when the book has it to
		// itself, else ones named after the file ("Dune.jpg").
		stem := strings.TrimSuffix(filepath.Base(f.Path), filepath.Ext(f.Path))
		if rerr != nil {
			dir = "" // no local pictures for a file that cannot be checked
		}
		l := dirListing(dir)
		if p := findImage(dir, l, stem, stem+"-cover", stem+".cover"); p != "" {
			local = []ImageMeta{{Kind: domain.ImagePoster, Path: p}}
		} else if own {
			local = AlbumArtwork(dir)
		}
	}
	if lib, err := r.Store.Libraries().Get(ctx, it.LibraryID); err == nil && len(files) > 0 {
		if root := rootOf(lib.Paths, files[0].Path); root != "" {
			if rel, err := filepath.Rel(root, files[0].Path); err == nil {
				rel = filepath.ToSlash(rel)
				fp := books.FromPath(rel, it.Kind == domain.ItemAudiobook && path.Ext(rel) != ".m4b")
				if f := books.Format(rel); f == "cbz" || f == "cbr" {
					fp.Authors = nil // comics are kept in series folders, not author folders
				}
				m = mergeMeta(m, fp)
			}
		}
	}

	now := db.Now()
	locked := lockedSet(it.LockedFields)
	set := func(field string, dst *string, v string) {
		if v != "" && !locked[field] {
			*dst = v
		}
	}
	set(domain.FieldOverview, &it.Overview, m.Description)
	if len(m.Date) == 10 {
		set(domain.FieldPremiereDate, &it.PremiereDate, m.Date)
	}
	if y := m.Year(); y > 0 && !locked[domain.FieldYear] {
		it.Year = &y
	}
	if m.Language != "" {
		it.OriginalLanguage = m.Language
	}
	it.MatchState = domain.MatchUnmatched
	terms := append([]string{it.Title, m.Series}, m.Authors...)
	it.SearchText = naming.SearchText(append(terms, m.Narrators...)...)
	it.MetadataRefreshedAt, it.UpdatedAt = &now, now

	return r.Store.InTx(ctx, func(tx db.Repos) error {
		md := tx.Metadata()
		if err := md.UpdateItem(ctx, it); err != nil {
			return err
		}
		if m.SeriesIndex > 0 && (it.IndexNumber == nil || *it.IndexNumber != int(m.SeriesIndex)) {
			n := int(m.SeriesIndex)
			it.IndexNumber = &n
			if err := tx.Items().UpdateNaming(ctx, it); err != nil {
				return err
			}
		}
		var credits []PersonCredit
		for i, a := range m.Authors {
			credits = append(credits, PersonCredit{Name: a, Role: "author", Order: i})
		}
		for i, n := range m.Narrators {
			credits = append(credits, PersonCredit{Name: n, Role: "narrator", Order: 100 + i})
		}
		if err := applyPeople(ctx, tx, it.ID, credits); err != nil {
			return err
		}
		if len(m.Subjects) > 0 && !locked[domain.FieldGenres] {
			if err := md.SetItemTags(ctx, it.ID, "genre", m.Subjects[:min(len(m.Subjects), 8)]); err != nil {
				return err
			}
		}
		if m.Publisher != "" {
			if err := md.SetItemTags(ctx, it.ID, "studio", []string{m.Publisher}); err != nil {
				return err
			}
		}
		ids, err := md.ExternalIDs(ctx, it.ID)
		if err != nil {
			return err
		}
		if m.ISBN != "" {
			ids[domain.ProviderISBN] = m.ISBN
			if err := md.SetExternalIDs(ctx, it.ID, ids); err != nil {
				return err
			}
		}
		// The series is a collection, as film series are.
		var cols []string
		if m.Series != "" {
			c, err := md.UpsertCollection(ctx, &domain.Collection{LibraryID: it.LibraryID, Title: m.Series,
				TmdbID: "series:" + music.Fold(m.Series)})
			if err != nil {
				return err
			}
			cols = []string{c.ID}
		}
		if err := md.SetItemCollections(ctx, it.ID, cols); err != nil {
			return err
		}
		if _, err := md.DeleteEmptyCollections(ctx); err != nil {
			return err
		}
		return saveMusicImages(ctx, md, it.ID, local, embedded, nil, true)
	})
}

// resolvedRoots returns library folders with symlinks resolved.
func resolvedRoots(roots []string) []string {
	out := make([]string, 0, len(roots))
	for _, r := range roots {
		if rr, err := filepath.EvalSymlinks(r); err == nil {
			out = append(out, rr)
		}
	}
	return out
}
