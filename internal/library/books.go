package library

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"path"
	"strings"
	"time"

	"muncher/internal/books"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library/naming"
	"muncher/internal/music"
)

// Book libraries hold books (EPUB, PDF and comic archives) and audiobooks.
// A book has one version per file, so the EPUB and PDF of one book are two
// versions of it. An audiobook's audio files in one folder are the parts of
// one version, in name order ("CD1/01.mp3" before "CD2/01.mp3"); an .m4b
// file is a whole audiobook by itself. The scan settles which book a file
// belongs to; the metadata refresh reads the rest (description, people,
// series, cover).

// DocInfo is what a book file's probe holds instead of ffprobe's answer.
type DocInfo struct {
	Format string `json:"format"`          // epub, pdf, cbz, cbr
	Pages  int    `json:"pages,omitempty"` // comic pages, EPUB chapters
	Error  string `json:"error,omitempty"` // why it cannot be read
}

// ReadDoc reads a book file's own metadata.
func ReadDoc(file, format string) (books.Meta, DocInfo) {
	info := DocInfo{Format: format}
	switch format {
	case "epub", "cbz":
		zr, err := zip.OpenReader(file)
		if err != nil {
			info.Error = "not a readable " + strings.ToUpper(format) + " file"
			return books.Meta{}, info
		}
		defer zr.Close()
		if format == "epub" {
			e, err := books.OpenEPUB(&zr.Reader)
			if err != nil {
				info.Error = "not a readable EPUB file"
				return books.Meta{}, info
			}
			info.Pages = len(e.Spine)
			return e.Meta, info
		}
		c, err := books.OpenComic(&zr.Reader)
		if err != nil {
			info.Error = "a comic archive without pages"
			return books.Meta{}, info
		}
		info.Pages = len(c.Pages)
		return c.Meta, info
	case "pdf":
		return books.PDFMeta(file), info
	}
	info.Error = "CBR (RAR) comics can be downloaded but not read in the browser"
	return books.Meta{}, info
}

// bookOf works out which book a file is.
func bookOf(t *musicTask) (meta books.Meta, kind domain.ItemKind, versionKey string, doc *DocInfo) {
	relNoExt := strings.TrimSuffix(t.f.rel, path.Ext(t.f.rel))
	if format := books.Format(t.f.rel); format != "" {
		m, info := ReadDoc(t.f.path, format)
		from := books.FromPath(t.f.rel, false)
		if format == "cbz" || format == "cbr" {
			// Comics are kept in series folders, not author folders.
			from.Authors = nil
			from = books.Merge(books.ComicFromName(path.Base(relNoExt)), from)
		}
		// One version per file: "Book.epub" and "Book.pdf" are two formats.
		return books.Merge(m, from), domain.ItemBook, t.f.rel, &info
	}
	var tags books.Meta
	if t.probe != nil {
		tags, _ = books.AudioMeta(t.probe.Tags)
	}
	// An .m4b is a whole book; other audio files are parts of their folder's.
	single := strings.EqualFold(path.Ext(t.f.rel), ".m4b")
	meta = books.Merge(tags, books.FromPath(t.f.rel, !single))
	versionKey = "parts:" + books.BookDir(t.f.rel)
	if single {
		versionKey = relNoExt
	}
	return meta, domain.ItemAudiobook, versionKey, nil
}

func (s *Scanner) fileBook(ctx context.Context, lib *domain.Library, t *musicTask, res *Result) error {
	if t.err != nil {
		s.Log.Warn("probe failed", "path", t.f.path, "err", t.err)
	}
	meta, kind, versionKey, doc := bookOf(t)
	if !s.hashNew(t) {
		return nil
	}
	now := s.now()
	return s.Store.InTx(ctx, func(r db.Repos) error {
		it, err := ensureBook(ctx, r, lib, kind, meta, now)
		if err != nil {
			return err
		}
		v, err := ensureVersion(ctx, r, it.ID, identity{versionKey: versionKey}, now)
		if err != nil {
			return err
		}
		file, err := placeFile(ctx, r, lib, t, v, it.ID, now, res)
		if err != nil {
			return err
		}
		t.versionID = v.ID
		if doc == nil {
			return storeProbe(ctx, r, t, file, v, now, res)
		}
		// A book file is described by what it says, not by ffprobe.
		raw, _ := json.Marshal(doc)
		file.ProbedAt, file.Probe, file.Container, file.ProbeError = &now, string(raw), doc.Format, doc.Error
		if err := r.Media().UpdateFileProbe(ctx, file); err != nil {
			return err
		}
		v.Container, v.Label = doc.Format, strings.ToUpper(doc.Format)
		return r.Media().UpdateVersionMedia(ctx, v)
	})
}

// bookKey identifies a book across scans: kind, first author and title.
func bookKey(kind domain.ItemKind, m books.Meta) string {
	author := ""
	if len(m.Authors) > 0 {
		author = music.Fold(m.Authors[0])
	}
	return string(kind) + ":" + author + ":" + music.Fold(m.Title)
}

// ensureBook finds or creates a book or audiobook. Call inside a transaction.
func ensureBook(ctx context.Context, r db.Repos, lib *domain.Library, kind domain.ItemKind, m books.Meta, now time.Time) (*domain.Item, error) {
	key := bookKey(kind, m)
	it, err := r.Items().GetByGroupKey(ctx, lib.ID, key)
	if !errors.Is(err, db.ErrNotFound) {
		return it, err
	}
	it = &domain.Item{ID: db.NewID(), LibraryID: lib.ID, Kind: kind, GroupKey: key, Title: m.Title,
		SortTitle: naming.SortTitle(m.Title), Year: intPtr(m.Year()), AddedAt: now, UpdatedAt: now,
		SearchText: naming.SearchText(append([]string{m.Title, m.Series}, m.Authors...)...)}
	if m.SeriesIndex > 0 {
		n := int(m.SeriesIndex)
		it.IndexNumber = &n
	}
	if len(m.Date) == 10 {
		it.PremiereDate = m.Date
	}
	return it, r.Items().Insert(ctx, it)
}

// renumberParts orders an audiobook version's files by name: part 1, 2 …
func (s *Scanner) renumberParts(ctx context.Context, versionIDs map[string]bool) error {
	for id := range versionIDs {
		files, err := s.Store.Media().ListFilesByVersion(ctx, id)
		if err != nil {
			return err
		}
		if len(files) < 2 {
			continue
		}
		names := make([]string, len(files))
		byName := map[string]*domain.MediaFile{}
		for i, f := range files {
			names[i] = f.Path
			byName[f.Path] = f
		}
		books.SortNatural(names)
		for i, n := range names {
			f := byName[n]
			if f.PartIndex == i+1 {
				continue
			}
			if err := s.Store.Media().MoveFile(ctx, f.ID, f.Path, f.VersionID, i+1, f.Mtime); err != nil {
				return err
			}
		}
	}
	return nil
}
