package api

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"muncher/internal/auth"
	"muncher/internal/books"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library"
)

// A KOReader sync server (the kosync protocol of koreader-sync-server), at
// /kosync/: in KOReader, Progress sync, Custom sync server, the server's
// address followed by /kosync. KOReader signs in with x-auth-user (the
// Muncher user name) and x-auth-key (the MD5 of the password, which is an
// app password here); accounts are made in Muncher, so registering from
// KOReader is refused as a server with registration switched off does.
//
// Places are kept per person and document (KOReader's partial MD5 of the
// file). When the document is a book file in the catalogue the person may
// see, the place is also written to the web reader's place: an EPUB's
// chapter (KOReader's DocFragment, which follows the spine) or a comic's or
// PDF's page. The other way, when the web reader moved on since, KOReader
// is offered the web reader's chapter (start of it) or page.

const (
	kosyncMaxDocuments = 10000
	kosyncDevice       = "Muncher"
	kosyncDeviceID     = "muncher-web-reader"
)

var kosyncDocRE = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// kosyncError answers as koreader-sync-server does: {"code", "message"}.
func kosyncError(w http.ResponseWriter, status, code int, msg string) {
	writeJSON(w, status, map[string]any{"code": code, "message": msg})
}

func kosyncUnauthorized(w http.ResponseWriter) {
	kosyncError(w, http.StatusUnauthorized, 2001, "Unauthorized")
}

// kosyncAuthed admits a KOReader request signed in with its user name and
// key, over an accepted transport.
func (s *server) kosyncAuthed(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.bookTransportOK(r) {
			kosyncError(w, http.StatusForbidden, 2003, httpRefused)
			return
		}
		name, key := r.Header.Get("x-auth-user"), r.Header.Get("x-auth-key")
		if name == "" || key == "" {
			kosyncUnauthorized(w)
			return
		}
		u, err := s.Auth.CheckKOSyncKey(r.Context(), name, key, clientIP(r))
		var rl *auth.RateLimitedError
		switch {
		case err == nil:
		case errors.As(err, &rl):
			w.Header().Set("Retry-After", retryAfter(rl.RetryAfter))
			kosyncError(w, http.StatusTooManyRequests, 2001, rl.Error())
			return
		case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrAccountDisabled):
			kosyncUnauthorized(w)
			return
		default:
			s.Log.Error("KOReader key check failed", "err", err)
			kosyncError(w, http.StatusBadGateway, 2000, "Unknown server error.")
			return
		}
		// The same rule as Muncher's own API: two-factor sign-in first.
		if must, err := s.mustSetUpTwoFactor(r.Context(), u); err != nil {
			s.Log.Error("two-factor requirement", "err", err)
			kosyncError(w, http.StatusBadGateway, 2000, "Unknown server error.")
			return
		} else if must {
			kosyncError(w, http.StatusForbidden, 2001, twoFactorFirst)
			return
		}
		h(w, withBookUser(r, u))
	})
}

func (s *server) kosyncCreateUser(w http.ResponseWriter, r *http.Request) {
	if !s.bookTransportOK(r) {
		kosyncError(w, http.StatusForbidden, 2003, httpRefused)
		return
	}
	kosyncError(w, http.StatusPaymentRequired, 2005,
		"User registration is disabled. Sign in with your Muncher user name and an app password made in Muncher (Account, App passwords).")
}

func (s *server) kosyncAuth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"authorized": "OK"})
}

func (s *server) kosyncHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"state": "OK"})
}

func clip(s string, n int) string {
	for utf8.RuneCountInString(s) > n {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

func (s *server) kosyncPut(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := bookUser(r)
	var req struct {
		Document   string          `json:"document"`
		Progress   json.RawMessage `json:"progress"`
		Percentage json.RawMessage `json:"percentage"`
		Device     string          `json:"device"`
		DeviceID   string          `json:"device_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if err := dec.Decode(&req); err != nil {
		kosyncError(w, http.StatusForbidden, 2003, "Invalid request")
		return
	}
	if req.Document == "" {
		kosyncError(w, http.StatusForbidden, 2004, "Field 'document' not provided.")
		return
	}
	if !kosyncDocRE.MatchString(req.Document) {
		kosyncError(w, http.StatusForbidden, 2007, "Field 'document' contains characters the read route cannot serve.")
		return
	}
	progress, ok1 := jsonText(req.Progress)
	pct, ok2 := jsonNumber(req.Percentage)
	if !ok1 || !ok2 || progress == "" || len(progress) > 4096 || req.Device == "" {
		kosyncError(w, http.StatusForbidden, 2003, "Invalid request")
		return
	}
	now := db.Now()
	rec := &domain.KOSyncProgress{UserID: u.ID, Document: req.Document, Progress: progress,
		Percentage: math.Max(0, math.Min(1, pct)), Device: clip(req.Device, 100), DeviceID: clip(req.DeviceID, 100), UpdatedAt: now}
	// The web reader's place, when the document is a book here.
	var bookID string
	if book, f := s.kosyncBook(ctx, u, req.Document); book != nil && book.Kind == domain.ItemBook {
		if loc := locatorFromKOReader(f, progress); loc != "" {
			bookID, rec.Locator = book.ID, loc
		}
	}
	// Counted and written together, so parallel requests cannot pass the cap.
	err := db.SetProgressCapped(ctx, s.Store, rec, kosyncMaxDocuments)
	if errors.Is(err, db.ErrTooManyPlaces) {
		kosyncError(w, http.StatusForbidden, 2003, "Too many documents")
		return
	}
	if err != nil {
		s.Log.Error("kosync progress", "err", err)
		kosyncError(w, http.StatusBadGateway, 2000, "Unknown server error.")
		return
	}
	if bookID != "" {
		if _, err := library.SaveReading(ctx, s.Store, u.ID, bookID, rec.Locator, rec.Percentage >= 1); err != nil {
			s.Log.Warn("could not keep KOReader's place for the web reader", "err", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": req.Document, "timestamp": now.Unix()})
}

func (s *server) kosyncGet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := bookUser(r)
	doc := r.PathValue("document")
	if !kosyncDocRE.MatchString(doc) {
		kosyncError(w, http.StatusForbidden, 2004, "Field 'document' not provided.")
		return
	}
	rec, err := s.Store.BookSync().GetProgress(ctx, u.ID, doc)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		s.Log.Error("kosync progress", "err", err)
		kosyncError(w, http.StatusBadGateway, 2000, "Unknown server error.")
		return
	}
	// Offer the web reader's place when it moved on since KOReader's.
	if book, f := s.kosyncBook(ctx, u, doc); book != nil && book.Kind == domain.ItemBook {
		if ud, err := s.Store.UserData().Get(ctx, u.ID, book.ID); err == nil && ud.Locator != "" &&
			(rec == nil || (ud.Locator != rec.Locator && ud.UpdatedAt.After(rec.UpdatedAt))) {
			if progress, pct, ok := koreaderFromLocator(f, ud.Locator); ok {
				rec = &domain.KOSyncProgress{Document: doc, Progress: progress, Percentage: pct, Device: kosyncDevice,
					DeviceID: kosyncDeviceID, UpdatedAt: ud.UpdatedAt}
			}
		}
	}
	if rec == nil {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": doc, "progress": rec.Progress, "percentage": rec.Percentage,
		"device": rec.Device, "device_id": rec.DeviceID, "timestamp": rec.UpdatedAt.Unix()})
}

// kosyncBook finds the book a document is: the first present file with
// that id whose book the person may see.
func (s *server) kosyncBook(ctx context.Context, u *domain.User, doc string) (*domain.Item, *domain.MediaFile) {
	ids, err := s.Store.BookSync().FilesByDigest(ctx, doc)
	if err != nil {
		return nil, nil
	}
	for _, id := range ids {
		f, err := s.Store.Media().GetFile(ctx, id)
		if err != nil {
			continue
		}
		v, err := s.Store.Media().GetVersion(ctx, f.VersionID)
		if err != nil {
			continue
		}
		if it, ok := s.opdsVisibleBook(ctx, u, v.ItemID); ok {
			return it, f
		}
	}
	return nil, nil
}

// jsonText reads a JSON string (or number) as text.
func jsonText(raw json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s), true
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String(), true
	}
	return "", false
}

// jsonNumber reads a JSON number (or a string holding one).
func jsonNumber(raw json.RawMessage) (float64, bool) {
	var f float64
	if json.Unmarshal(raw, &f) == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return f, true
	}
	if s, ok := jsonText(raw); ok {
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f, true
		}
	}
	return 0, false
}

// docPages is how many chapters (EPUB) or pages (comic) a book file has, as
// the scan read it (0 when unknown).
func docPages(f *domain.MediaFile) int {
	var info library.DocInfo
	if json.Unmarshal([]byte(f.Probe), &info) != nil {
		return 0
	}
	return info.Pages
}

var docFragmentRE = regexp.MustCompile(`^/body/DocFragment\[(\d+)\]`)

// locatorFromKOReader turns KOReader's place in a file into the web
// reader's: an EPUB XPointer's DocFragment (1 for the first spine item) into
// {"spine": n}, a comic's or PDF's page number (from 1) into {"page": n}.
// It returns "" for what cannot be mapped.
func locatorFromKOReader(f *domain.MediaFile, progress string) string {
	pages := docPages(f)
	switch books.Format(f.Path) {
	case "epub":
		m := docFragmentRE.FindStringSubmatch(progress)
		if m == nil {
			return ""
		}
		n, err := strconv.Atoi(m[1])
		if err != nil || n < 1 || (pages > 0 && n > pages) {
			return ""
		}
		return `{"spine":` + strconv.Itoa(n-1) + `,"scroll":0}`
	case "cbz", "pdf":
		n, err := strconv.Atoi(strings.TrimSpace(progress))
		if err != nil || n < 1 || (pages > 0 && n > pages) || n > 1_000_000 {
			return ""
		}
		return `{"page":` + strconv.Itoa(n-1) + `}`
	}
	return ""
}

// koreaderFromLocator is the other way: the web reader's place as KOReader's
// (the start of the chapter, or the page) with how far through the book it
// is. Only places of the file's own kind map, and only when the number of
// chapters or pages is known.
func koreaderFromLocator(f *domain.MediaFile, locator string) (string, float64, bool) {
	var loc struct {
		Spine  *int     `json:"spine"`
		Page   *int     `json:"page"`
		Scroll *float64 `json:"scroll"`
	}
	pages := docPages(f)
	if json.Unmarshal([]byte(locator), &loc) != nil || pages <= 0 {
		return "", 0, false
	}
	switch books.Format(f.Path) {
	case "epub":
		if loc.Spine == nil || *loc.Spine < 0 || *loc.Spine >= pages {
			return "", 0, false
		}
		at := float64(*loc.Spine)
		if loc.Scroll != nil {
			at += math.Max(0, math.Min(1, *loc.Scroll))
		}
		return "/body/DocFragment[" + strconv.Itoa(*loc.Spine+1) + "]/body", math.Min(1, at/float64(pages)), true
	case "cbz":
		if loc.Page == nil || *loc.Page < 0 || *loc.Page >= pages {
			return "", 0, false
		}
		return strconv.Itoa(*loc.Page + 1), float64(*loc.Page+1) / float64(pages), true
	}
	return "", 0, false
}
