package api

import (
	"errors"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/downloads"
)

// attachment sends a file for saving, with a safe file name.
// attachment sends an open file as a download and closes it.
func attachment(w http.ResponseWriter, r *http.Request, fh *os.File, name, contentType string) {
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil || !st.Mode().IsRegular() {
		writeError(w, http.StatusNotFound, "not_found", "file not available")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, "", st.ModTime(), fh)
}

// mayDownload checks the user's right to download files; ok is false after answering.
func (s *server) mayDownload(w http.ResponseWriter, r *http.Request) (copies bool, ok bool) {
	if s.Downloads == nil {
		writeError(w, http.StatusNotFound, "not_found", "downloads are not available")
		return false, false
	}
	files, copies, err := s.Downloads.Allowed(r.Context(), principal(r).User)
	if err != nil {
		s.internalError(w, "download rights", err)
		return false, false
	}
	if !files {
		writeError(w, http.StatusForbidden, "forbidden", downloads.ErrNotAllowed.Error())
		return false, false
	}
	return copies, true
}

// downloadOriginal sends a media file as it is, to keep.
func (s *server) downloadOriginal(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mayDownload(w, r); !ok {
		return
	}
	fh, _, f, err := s.openSafe(r, r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "file not available")
		return
	}
	name := filepath.Base(f.Path)
	if v, err := s.Store.Media().GetVersion(r.Context(), f.VersionID); err == nil {
		if it, err := s.Store.Items().Get(r.Context(), v.ItemID); err == nil {
			show := ""
			if it.ShowID != "" {
				if sh, err := s.Store.Items().Get(r.Context(), it.ShowID); err == nil {
					show = sh.Title
				}
			}
			name = downloads.FileName(it, show, "", strings.TrimPrefix(filepath.Ext(f.Path), "."))
		}
	}
	ct := mimeTypes[f.Container]
	if ct == "" {
		ct = "application/octet-stream"
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "download.original", p.User.Username+" downloaded "+name, nil)
	attachment(w, r, fh, name, ct)
}

type downloadJSON struct {
	ID         string     `json:"id"`
	ItemID     string     `json:"itemId"`
	Title      string     `json:"title"`
	Quality    string     `json:"quality"`
	State      string     `json:"state"`
	Progress   float64    `json:"progress"`
	Size       *int64     `json:"size,omitempty"`
	Error      string     `json:"error,omitempty"`
	FileName   string     `json:"fileName"`
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
}

func toDownloadJSON(d *domain.Download) downloadJSON {
	return downloadJSON{d.ID, d.ItemID, strings.TrimSuffix(d.FileName, ".mp4"), d.Quality, d.State, d.Progress, d.Size, d.Error,
		d.FileName, d.CreatedAt, d.FinishedAt, d.ExpiresAt}
}

func (s *server) createDownload(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mayDownload(w, r); !ok {
		return
	}
	var req struct {
		VersionID string `json:"versionId"`
		Quality   string `json:"quality"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	it, err := s.Store.Items().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get item", err)
		return
	}
	d, err := s.Downloads.Create(r.Context(), principal(r).User, it, req.VersionID, req.Quality)
	switch {
	case errors.Is(err, db.ErrNotFound):
		notVisible(w)
	case errors.Is(err, downloads.ErrBadInput):
		writeError(w, http.StatusUnprocessableEntity, "invalid", "choose a movie or episode, one of its versions, and 1080p, 720p or 480p")
	case errors.Is(err, downloads.ErrTooMany):
		writeError(w, http.StatusConflict, "too_many", err.Error())
	case errors.Is(err, downloads.ErrNotAllowed), errors.Is(err, downloads.ErrNoFFmpeg):
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
	case err != nil:
		s.internalError(w, "create download", err)
	default:
		writeJSON(w, http.StatusAccepted, toDownloadJSON(d))
	}
}

func (s *server) myDownloads(w http.ResponseWriter, r *http.Request) {
	if s.Downloads == nil {
		writeError(w, http.StatusNotFound, "not_found", "downloads are not available")
		return
	}
	u := principal(r).User
	files, copies, err := s.Downloads.Allowed(r.Context(), u)
	if err != nil {
		s.internalError(w, "download rights", err)
		return
	}
	list, err := s.Store.Downloads().ListByUser(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, "list downloads", err)
		return
	}
	st, _ := s.Downloads.LoadSettings(r.Context())
	out := make([]downloadJSON, len(list))
	for i, d := range list {
		out[i] = toDownloadJSON(d)
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files, "copies": copies, "keepDays": st.KeepDays,
		"qualities": domain.DownloadQualities, "items": out})
}

// ownDownload loads a copy of the signed-in user (admins may see any).
func (s *server) ownDownload(w http.ResponseWriter, r *http.Request) (*domain.Download, bool) {
	if s.Downloads == nil {
		writeError(w, http.StatusNotFound, "not_found", "downloads are not available")
		return nil, false
	}
	d, err := s.Store.Downloads().Get(r.Context(), r.PathValue("id"))
	p := principal(r)
	if err != nil || (d.UserID != p.User.ID && !p.User.Role.IsAdmin()) {
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			s.internalError(w, "get download", err)
			return nil, false
		}
		writeError(w, http.StatusNotFound, "not_found", "no such download")
		return nil, false
	}
	return d, true
}

func (s *server) downloadCopy(w http.ResponseWriter, r *http.Request) {
	d, ok := s.ownDownload(w, r)
	if !ok {
		return
	}
	// Rights and access may have changed since the copy was made.
	if _, ok := s.mayDownload(w, r); !ok {
		return
	}
	if vis, err := s.itemVisible(r.Context(), r, d.ItemID); err != nil || !vis {
		writeError(w, http.StatusNotFound, "not_found", "no such download")
		return
	}
	if d.State != domain.DownloadReady {
		writeError(w, http.StatusConflict, "not_ready", downloads.ErrNotReady.Error())
		return
	}
	fh, err := os.Open(s.Downloads.Path(d))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "file not available")
		return
	}
	attachment(w, r, fh, d.FileName, "video/mp4")
}

func (s *server) deleteDownload(w http.ResponseWriter, r *http.Request) {
	d, ok := s.ownDownload(w, r)
	if !ok {
		return
	}
	if err := s.Downloads.Delete(r.Context(), d); err != nil {
		s.internalError(w, "delete download", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) getDownloadSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.Downloads.LoadSettings(r.Context())
	if err != nil {
		s.internalError(w, "download settings", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": st, "ffmpeg": s.Downloads.FFmpeg != ""})
}

func (s *server) putDownloadSettings(w http.ResponseWriter, r *http.Request) {
	var st downloads.Settings
	if !decodeJSON(w, r, &st) {
		return
	}
	if err := s.Downloads.SaveSettings(r.Context(), st); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "settings.downloads", "Download settings changed by "+p.User.Username, nil)
	s.getDownloadSettings(w, r)
}

// ── Jellyfin-compatible ──────────────────────────────────────────────────

// jfDownload sends an item's file as it is, for apps that download.
func (s *jfServer) jfDownload(w http.ResponseWriter, r *http.Request) {
	it, ok := s.visibleItem(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	if s.Downloads == nil {
		jfError(w, http.StatusForbidden, "Forbidden")
		return
	}
	if files, _, err := s.Downloads.Allowed(r.Context(), s.user(r)); err != nil || !files {
		jfError(w, http.StatusForbidden, "Forbidden")
		return
	}
	msid := jfQuery(r, "MediaSourceId")
	sources, err := s.mediaSources(r.Context(), it, &msid)
	if err != nil || len(sources) == 0 {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	fh, _, f, err := s.openSafe(r, sources[0].file.ID)
	if err != nil {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	show := ""
	if it.ShowID != "" {
		if sh, err := s.Store.Items().Get(r.Context(), it.ShowID); err == nil {
			show = sh.Title
		}
	}
	ct := mimeTypes[f.Container]
	if ct == "" {
		ct = "application/octet-stream"
	}
	attachment(w, r, fh, downloads.FileName(it, show, "", strings.TrimPrefix(filepath.Ext(f.Path), ".")), ct)
}
