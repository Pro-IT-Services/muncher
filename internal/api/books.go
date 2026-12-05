package api

import (
	"archive/zip"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"muncher/internal/books"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library"
	"muncher/internal/library/naming"
	"muncher/internal/probe"
)

// Books for the web app: browsing a book library, audiobooks as one
// timeline over their parts, reading progress, and the reader. The reader
// shows an EPUB's pages in a sandboxed frame (no scripts) and a comic's
// pages as images; their addresses carry a signed token, because pages in
// a sandboxed frame are fetched without the session cookie. A token opens
// one file, for a few hours, and only while the session that opened it is
// still signed in.

// ── browsing ─────────────────────────────────────────────────────────────

func (s *server) libraryBooks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	lib, err := s.Store.Libraries().Get(ctx, r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get library", err)
		return
	}
	if lib.Kind != domain.LibraryBooks {
		writeError(w, http.StatusNotFound, "not_found", "not a book library")
		return
	}
	switch view := r.PathValue("view"); view {
	case "authors", "narrators":
		role := strings.TrimSuffix(view, "s")
		people, err := s.Store.Metadata().LibraryPeople(ctx, principal(r).User.ID, lib.ID, role)
		if err != nil {
			s.internalError(w, "list people", err)
			return
		}
		out := make([]map[string]any, len(people))
		for i, p := range people {
			out[i] = map[string]any{"id": p.ID, "name": p.Name, "imageId": p.ImageID, "count": p.Credits}
		}
		writeJSON(w, http.StatusOK, map[string]any{"total": len(out), "items": out})
		return
	case "series":
		cols, err := s.Store.Metadata().LibraryCollections(ctx, principal(r).User.ID, lib.ID)
		if err != nil {
			s.internalError(w, "list series", err)
			return
		}
		out := make([]map[string]any, len(cols))
		for i, c := range cols {
			out[i] = map[string]any{"id": c.ID, "title": c.Title, "count": c.Items, "posterId": c.PosterID}
		}
		writeJSON(w, http.StatusOK, map[string]any{"total": len(out), "items": out})
		return
	case "all", "books", "audiobooks":
		limit, ok := queryLimit(w, r, 100, 500)
		if !ok {
			return
		}
		q := r.URL.Query()
		offset, _ := strconv.Atoi(q.Get("offset"))
		iq := domain.ItemQuery{UserID: principal(r).User.ID, LibraryIDs: []string{lib.ID}, Limit: limit, Offset: max(0, offset),
			Kinds: []domain.ItemKind{domain.ItemBook, domain.ItemAudiobook}}
		if view == "books" {
			iq.Kinds = []domain.ItemKind{domain.ItemBook}
		} else if view == "audiobooks" {
			iq.Kinds = []domain.ItemKind{domain.ItemAudiobook}
		}
		switch q.Get("sort") {
		case "", "title":
			iq.Sort = domain.QuerySortTitle
		case "added":
			iq.Sort, iq.Desc = domain.QuerySortAdded, true
		case "year":
			iq.Sort, iq.Desc = domain.QuerySortYear, true
		case "played":
			iq.Sort, iq.Desc = domain.QuerySortPlayed, true
		default:
			writeError(w, http.StatusBadRequest, "bad_request", "sort must be title, added, year or played")
			return
		}
		if g := q.Get("genre"); g != "" {
			iq.Genre = naming.Fold(g)
		}
		switch q.Get("state") {
		case "reading":
			iq.Resumable = true
		case "finished":
			yes := true
			iq.Played = &yes
		}
		ids, total, err := s.Store.Items().Query(ctx, iq)
		if err != nil {
			s.internalError(w, "list books", err)
			return
		}
		cards, err := s.Store.Items().Cards(ctx, iq.UserID, ids)
		if err != nil {
			s.internalError(w, "list books", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"total": total, "items": s.cards(ctx, principal(r).User, cards)})
		return
	}
	writeError(w, http.StatusNotFound, "not_found", "choose all, books, audiobooks, authors, narrators or series")
}

// ── audiobooks ───────────────────────────────────────────────────────────

type bookPart struct {
	FileID     string `json:"fileId"`
	StartMs    int64  `json:"startMs"`
	DurationMs int64  `json:"durationMs"`
	Container  string `json:"container"`
	Codec      string `json:"codec"`
}

type bookChapter struct {
	Title   string `json:"title"`
	StartMs int64  `json:"startMs"`
}

// audiobookParts lays an audiobook's files end to end and lists its
// chapters: each file's own, or the file itself as one.
func (s *server) audiobookParts(ctx context.Context, it *domain.Item) ([]bookPart, []bookChapter, int64, error) {
	versions, err := s.Store.Media().ListVersions(ctx, it.ID)
	if err != nil {
		return nil, nil, 0, err
	}
	parts := []bookPart{}
	chapters := []bookChapter{}
	var at int64
	for _, v := range versions {
		files, err := s.Store.Media().ListFilesByVersion(ctx, v.ID)
		if err != nil {
			return nil, nil, 0, err
		}
		for _, f := range files {
			if f.MissingSince != nil || f.DurationMs == nil {
				continue
			}
			p := bookPart{FileID: f.ID, StartMs: at, DurationMs: *f.DurationMs, Container: f.Container}
			if streams, err := s.Store.Media().ListStreams(ctx, f.ID); err == nil {
				if a := probe.MainAudio(streams); a != nil {
					p.Codec = a.Codec
				}
			}
			parts = append(parts, p)
			chs, _ := s.Store.Media().ListChapters(ctx, f.ID)
			if len(chs) > 0 {
				for i, c := range chs {
					title := c.Title
					if title == "" {
						title = "Chapter " + strconv.Itoa(len(chapters)+1)
					}
					if i == 0 && c.StartMs > 0 {
						c.StartMs = 0
					}
					chapters = append(chapters, bookChapter{Title: title, StartMs: at + c.StartMs})
				}
			} else {
				title := ""
				if res, err := probe.Parse([]byte(f.Probe), path.Ext(f.Path)); err == nil {
					_, title = books.AudioMeta(res.Tags)
				}
				if title == "" || strings.EqualFold(title, it.Title) {
					title = "Part " + strconv.Itoa(len(parts))
				}
				chapters = append(chapters, bookChapter{Title: title, StartMs: at})
			}
			at += *f.DurationMs
		}
		break // one version: the first with files
	}
	return parts, chapters, at, nil
}

func (s *server) audiobook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	it, err := s.Store.Items().Get(ctx, r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get item", err)
		return
	}
	if it.Kind != domain.ItemAudiobook {
		writeError(w, http.StatusNotFound, "not_found", "not an audiobook")
		return
	}
	parts, chapters, total, err := s.audiobookParts(ctx, it)
	if err != nil {
		s.internalError(w, "audiobook parts", err)
		return
	}
	var pos int64
	finished := false
	if ud, err := s.Store.UserData().Get(ctx, principal(r).User.ID, it.ID); err == nil {
		pos, finished = ud.PositionMs, ud.Played
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": it.ID, "title": it.Title, "parts": parts, "chapters": chapters,
		"durationMs": total, "positionMs": pos, "finished": finished})
}

// ── reading progress ─────────────────────────────────────────────────────

func (s *server) saveReading(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Locator  json.RawMessage `json:"locator"`
		Finished bool            `json:"finished"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	loc := strings.TrimSpace(string(req.Locator))
	if loc == "null" {
		loc = ""
	}
	if len(loc) > 2048 || (loc != "" && !json.Valid([]byte(loc))) {
		writeError(w, http.StatusBadRequest, "bad_request", "the locator must be a small JSON value")
		return
	}
	d, err := library.SaveReading(r.Context(), s.Store, principal(r).User.ID, r.PathValue("id"), loc, req.Finished)
	switch {
	case errors.Is(err, library.ErrNotReadable):
		writeError(w, http.StatusUnprocessableEntity, "not_readable", err.Error())
	case err != nil:
		s.libraryError(w, "save reading", err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"finished": d.Played, "locator": json.RawMessage(nonEmptyJSON(d.Locator))})
	}
}

func nonEmptyJSON(s string) string {
	if s == "" {
		return "null"
	}
	return s
}

// ── the reader ───────────────────────────────────────────────────────────

var readKey = func() []byte {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return b
}()

const readLifetime = 4 * time.Hour

type readClaims struct {
	User    string `json:"u"`
	Session string `json:"s"` // the sign-in that opened the book
	File    string `json:"f"`
	Expires int64  `json:"e"`
}

// readSessionLive reports whether the reader's user and sign-in still work
// (and the user need not turn on two-factor sign-in first).
func (s *server) readSessionLive(ctx context.Context, c readClaims) bool {
	u, err := s.Store.Users().Get(ctx, c.User)
	if err != nil || u.Disabled || c.Session == "" {
		return false
	}
	if must, err := s.mustSetUpTwoFactor(ctx, u); err != nil || must {
		return false
	}
	tokens, err := s.Store.Tokens().ListByUser(ctx, u.ID)
	if err != nil {
		return false
	}
	now := time.Now()
	for _, t := range tokens {
		if t.ID == c.Session {
			return t.Usable(now)
		}
	}
	return false
}

func signRead(c readClaims) string {
	b, _ := json.Marshal(c)
	payload := base64.RawURLEncoding.EncodeToString(b)
	m := hmac.New(sha256.New, readKey)
	m.Write([]byte(payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func verifyRead(tok string) (readClaims, bool) {
	var c readClaims
	payload, sig, ok := strings.Cut(tok, ".")
	if !ok {
		return c, false
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	m := hmac.New(sha256.New, readKey)
	m.Write([]byte(payload))
	if err != nil || !hmac.Equal(got, m.Sum(nil)) {
		return c, false
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil || json.Unmarshal(b, &c) != nil || time.Now().Unix() > c.Expires {
		return c, false
	}
	return c, true
}

// openRead starts reading a book file: what the reader needs to show it.
func (s *server) openRead(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	path, f, err := s.safeFile(r, r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "file not available")
		return
	}
	v, err := s.Store.Media().GetVersion(ctx, f.VersionID)
	if err != nil {
		s.internalError(w, "get version", err)
		return
	}
	it, err := s.Store.Items().Get(ctx, v.ItemID)
	if err != nil {
		s.libraryError(w, "get item", err)
		return
	}
	p := principal(r)
	user := p.User.ID
	session := ""
	if p.Token != nil {
		session = p.Token.ID
	}
	tok := signRead(readClaims{User: user, Session: session, File: f.ID, Expires: time.Now().Add(readLifetime).Unix()})
	out := map[string]any{"itemId": it.ID, "title": it.Title, "base": "/api/v1/read/" + tok + "/", "format": books.Format(path),
		"locator": nil, "finished": false}
	if ud, err := s.Store.UserData().Get(ctx, user, it.ID); err == nil {
		out["finished"] = ud.Played
		if ud.Locator != "" {
			out["locator"] = json.RawMessage(ud.Locator)
		}
	}
	switch out["format"] {
	case "epub", "cbz":
		zr, err := zip.OpenReader(path)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "unreadable", "this book file cannot be opened")
			return
		}
		defer zr.Close()
		if out["format"] == "epub" {
			e, err := books.OpenEPUB(&zr.Reader)
			if err != nil {
				writeError(w, http.StatusUnprocessableEntity, "unreadable", "this EPUB cannot be read")
				return
			}
			spine := make([]string, len(e.Spine))
			for i, s := range e.Spine {
				spine[i] = s.Href
			}
			out["spine"], out["toc"] = spine, e.TOC
		} else {
			c, err := books.OpenComic(&zr.Reader)
			if err != nil {
				writeError(w, http.StatusUnprocessableEntity, "unreadable", "this comic has no pages")
				return
			}
			out["pages"] = len(c.Pages)
		}
	case "pdf":
	default:
		writeError(w, http.StatusUnprocessableEntity, "unreadable", "this format cannot be read in the browser; download it instead")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// The reader's own stylesheet, added to every EPUB page: the reader picks
// the theme and the text size.
var readerThemes = map[string][2]string{
	"dark": {"#16130f", "#e9e2d6"}, "light": {"#fbfaf7", "#1d1b18"}, "sepia": {"#f4ecd8", "#3b2f22"},
}

func readerCSS(theme string, size int) string {
	t, ok := readerThemes[theme]
	if !ok {
		t = readerThemes["dark"]
	}
	return fmt.Sprintf(`html{background:%[1]s!important;color:%[2]s!important}
body{max-width:40em;margin:0 auto!important;padding:2em 1.4em 4em!important;font-size:%[3]d%%!important;line-height:1.6;
background:transparent!important;color:inherit!important;font-family:Georgia,"Iowan Old Style",serif}
a{color:inherit}img,svg,video{max-width:100%%!important;height:auto!important}
*{color:inherit!important;background-color:transparent!important}`, t[0], t[1], size)
}

var headEndRE = regexp.MustCompile(`(?i)</head>`)

// readFile serves the reader's pages: EPUB entries, comic pages, the PDF.
func (s *server) readFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, ok := verifyRead(r.PathValue("token"))
	if !ok || !s.readSessionLive(ctx, c) {
		writeError(w, http.StatusNotFound, "not_found", "this reading address has expired; open the book again")
		return
	}
	// The file must still be in the catalogue, present, inside its library
	// (symlinks resolved), and something the user may see.
	bookFh, _, f, err := s.openSafe(r, c.File)
	if bookFh != nil {
		defer bookFh.Close()
	}
	if err == nil {
		var v *domain.Version
		if v, err = s.Store.Media().GetVersion(ctx, f.VersionID); err == nil {
			var vis bool
			if vis, err = s.Store.Items().Visible(ctx, c.User, v.ItemID); err == nil && !vis {
				err = db.ErrNotFound
			}
		}
	}
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "book not available")
		return
	}
	h := w.Header()
	// Shown in the app's own frame, never scripted, never anywhere else.
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Cache-Control", "private, max-age=3600")
	rest := r.PathValue("rest")
	format := books.Format(f.Path)
	if format == "pdf" {
		if rest != "file" {
			writeError(w, http.StatusNotFound, "not_found", "no such page")
			return
		}
		fh := bookFh
		st, err := fh.Stat()
		if err != nil {
			writeError(w, http.StatusNotFound, "not_found", "book not available")
			return
		}
		// The browser's own PDF viewer shows it; it cannot run in a sandbox.
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'self'")
		h.Set("Content-Type", "application/pdf")
		http.ServeContent(w, r, "", st.ModTime(), fh)
		return
	}
	if rest == "__reader.css" {
		size, err := strconv.Atoi(r.URL.Query().Get("size"))
		if err != nil {
			size = 100
		}
		h.Set("Content-Type", "text/css; charset=utf-8")
		h.Set("Content-Security-Policy", "default-src 'none'")
		_, _ = w.Write([]byte(readerCSS(r.URL.Query().Get("theme"), max(60, min(size, 250)))))
		return
	}
	var zr *zip.Reader
	bst, err := bookFh.Stat()
	if err == nil {
		zr, err = zip.NewReader(bookFh, bst.Size())
	}
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "book not available")
		return
	}
	entry := rest
	if format == "cbz" {
		n, err := strconv.Atoi(strings.TrimPrefix(rest, "page/"))
		cm, cerr := books.OpenComic(zr)
		if err != nil || cerr != nil || !strings.HasPrefix(rest, "page/") || n < 0 || n >= len(cm.Pages) {
			writeError(w, http.StatusNotFound, "not_found", "no such page")
			return
		}
		entry = cm.Pages[n]
	}
	zf := books.Find(zr, entry)
	if zf == nil || zf.FileInfo().IsDir() {
		writeError(w, http.StatusNotFound, "not_found", "no such page")
		return
	}
	data, err := books.ReadEntry(zf, books.MaxEntry)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "page too large")
		return
	}
	ct := mime.TypeByExtension(strings.ToLower(path.Ext(entry)))
	switch strings.ToLower(path.Ext(entry)) {
	case ".xhtml", ".html", ".htm":
		ct = "application/xhtml+xml"
		if strings.ToLower(path.Ext(entry)) != ".xhtml" {
			ct = "text/html; charset=utf-8"
		}
		q := r.URL.Query()
		link := `<link rel="stylesheet" href="` + strings.Repeat("../", strings.Count(entry, "/")) +
			"__reader.css?theme=" + urlQueryEscape(q.Get("theme")) + "&amp;size=" + urlQueryEscape(q.Get("size")) + `"/>`
		if loc := headEndRE.FindIndex(data); loc != nil {
			data = append(data[:loc[0]:loc[0]], append([]byte(link), data[loc[0]:]...)...)
		}
	case ".css":
		ct = "text/css; charset=utf-8"
	case ".svg":
		ct = "image/svg+xml"
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	// The book's own pages may style themselves and show their pictures,
	// nothing else: no scripts, no forms, no outside addresses.
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; "+
		"font-src 'self' data:; media-src 'self'; frame-ancestors 'self'; sandbox allow-same-origin")
	h.Set("Content-Type", ct)
	_, _ = w.Write(data)
}

func urlQueryEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			b.WriteByte(c)
		}
	}
	return b.String()
}
