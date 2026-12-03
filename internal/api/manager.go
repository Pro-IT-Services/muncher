package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/jobs"
	"muncher/internal/manager"
	"muncher/internal/metadata"
)

func (s *server) managerError(w http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, manager.ErrNotManaged):
		writeError(w, http.StatusConflict, "read_only", err.Error())
	case errors.Is(err, manager.ErrState):
		writeError(w, http.StatusConflict, "wrong_state", err.Error())
	case errors.Is(err, manager.ErrBusy):
		writeError(w, http.StatusConflict, "busy", err.Error())
	case errors.Is(err, manager.ErrNoSubtitleAccount):
		writeError(w, http.StatusConflict, "no_account", err.Error())
	case errors.Is(err, manager.ErrSubtitleAuth), errors.Is(err, manager.ErrSubtitleQuota):
		writeError(w, http.StatusBadGateway, "upstream", err.Error())
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "not found")
	default:
		s.internalError(w, what, err)
	}
}

// ── library manager settings ─────────────────────────────────────────────

func (s *server) getManagerSettings(w http.ResponseWriter, r *http.Request) {
	lib, err := s.Store.Libraries().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get library", err)
		return
	}
	t := manager.TemplatesOf(lib)
	example := map[string]string{
		"movie":   filepath.Join(manager.Render(t.MovieFolder, map[string]string{"title": "Blade Runner", "year": "1982"}), manager.Render(t.MovieFile, map[string]string{"title": "Blade Runner", "year": "1982", "edition": "Final Cut", "resolution": "1080p"})+".mkv"),
		"episode": filepath.Join(manager.Render(t.ShowFolder, map[string]string{"title": "Lost", "year": "2004"}), manager.Render(t.SeasonFolder, map[string]string{"season": "1"}), manager.Render(t.EpisodeFile, map[string]string{"show": "Lost", "season": "1", "episode": "4", "title": "Walkabout"})+".mkv"),
	}
	writeJSON(w, http.StatusOK, map[string]any{"writeMode": lib.WriteMode, "templates": t, "defaults": manager.DefaultTemplates,
		"fields": manager.Fields, "examples": example})
}

func (s *server) putManagerSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WriteMode string            `json:"writeMode"`
		Templates manager.Templates `json:"templates"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	before, err := s.Store.Libraries().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get library", err)
		return
	}
	lib, err := s.Manager.SetTemplates(r.Context(), before.ID, req.WriteMode, req.Templates)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	p := principal(r)
	if before.WriteMode != lib.WriteMode {
		severity, what := "warn", "may now change the folders of"
		if lib.WriteMode != "managed" {
			severity, what = "info", "made read-only"
		}
		s.Activity.Add(r.Context(), p.User.ID, severity, "library.write_mode", p.User.Username+" "+what+" "+lib.Name, map[string]any{"library": lib.ID})
	}
	s.getManagerSettings(w, r)
}

// ── batches ──────────────────────────────────────────────────────────────

type opJSON struct {
	Seq    int    `json:"seq"`
	Op     string `json:"op"`
	Src    string `json:"src,omitempty"` // relative to the library folder
	Dst    string `json:"dst,omitempty"`
	State  string `json:"state"`
	Error  string `json:"error,omitempty"`
	ItemID string `json:"itemId,omitempty"`
}

type batchJSON struct {
	ID         string          `json:"id"`
	LibraryID  string          `json:"libraryId"`
	Kind       string          `json:"kind"`
	State      string          `json:"state"`
	Summary    json.RawMessage `json:"summary"`
	Error      string          `json:"error,omitempty"`
	CreatedAt  time.Time       `json:"createdAt"`
	FinishedAt *time.Time      `json:"finishedAt,omitempty"`
	Ops        []opJSON        `json:"ops,omitempty"`
}

func (s *server) batchJSON(ctx context.Context, b *domain.Batch, withOps bool) (batchJSON, error) {
	sum := json.RawMessage(b.Summary)
	if !json.Valid(sum) {
		sum = json.RawMessage("{}")
	}
	out := batchJSON{b.ID, b.LibraryID, b.Kind, b.State, sum, b.Error, b.CreatedAt, b.FinishedAt, nil}
	if !withOps {
		return out, nil
	}
	lib, err := s.Store.Libraries().Get(ctx, b.LibraryID)
	if err != nil {
		return out, err
	}
	ops, err := s.Store.Manager().Ops(ctx, b.ID)
	if err != nil {
		return out, err
	}
	rel := func(p string) string {
		if p == "" {
			return ""
		}
		for _, root := range lib.Paths {
			if real, err := filepath.EvalSymlinks(root); err == nil {
				root = real
			}
			if r, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(r, "..") {
				if len(lib.Paths) > 1 {
					return filepath.Join(filepath.Base(root), r)
				}
				return r
			}
		}
		return filepath.Base(p)
	}
	out.Ops = []opJSON{}
	for _, o := range ops {
		out.Ops = append(out.Ops, opJSON{o.Seq, o.Op, rel(o.Src), rel(o.Dst), o.State, o.Error, o.ItemID})
	}
	return out, nil
}

func (s *server) savePlan(w http.ResponseWriter, r *http.Request, plan *manager.Plan, err error) {
	if err != nil {
		s.managerError(w, "plan", err)
		return
	}
	if len(plan.Ops) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"batch": nil, "conflicts": plan.Conflicts, "unchanged": plan.Unchanged})
		return
	}
	if err := plan.Save(r.Context(), s.Store); err != nil {
		s.internalError(w, "save plan", err)
		return
	}
	b, err := s.Store.Manager().GetBatch(r.Context(), plan.Batch.ID)
	if err != nil {
		s.internalError(w, "get batch", err)
		return
	}
	j, err := s.batchJSON(r.Context(), b, true)
	if err != nil {
		s.internalError(w, "batch", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"batch": j, "conflicts": plan.Conflicts, "unchanged": plan.Unchanged})
}

func (s *server) planRename(w http.ResponseWriter, r *http.Request) {
	plan, err := manager.PlanRename(r.Context(), s.Store, r.PathValue("id"), principal(r).User.ID)
	s.savePlan(w, r, plan, err)
}

func (s *server) planExport(w http.ResponseWriter, r *http.Request) {
	var opts manager.ExportOptions
	if !decodeJSON(w, r, &opts) {
		return
	}
	if !opts.NFO && !opts.Artwork {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "choose NFO files, artwork or both")
		return
	}
	plan, err := manager.PlanExport(r.Context(), s.Store, s.Manager.Images, r.PathValue("id"), principal(r).User.ID, s.Manager.StageDir, opts)
	s.savePlan(w, r, plan, err)
}

func (s *server) listBatches(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Manager().Batches(r.Context(), r.PathValue("id"), 30)
	if err != nil {
		s.internalError(w, "batches", err)
		return
	}
	out := []batchJSON{}
	for _, b := range list {
		j, _ := s.batchJSON(r.Context(), b, false)
		out = append(out, j)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) getBatch(w http.ResponseWriter, r *http.Request) {
	b, err := s.Store.Manager().GetBatch(r.Context(), r.PathValue("id"))
	if err != nil {
		s.managerError(w, "get batch", err)
		return
	}
	j, err := s.batchJSON(r.Context(), b, true)
	if err != nil {
		s.internalError(w, "batch", err)
		return
	}
	writeJSON(w, http.StatusOK, j)
}

func (s *server) runBatch(undo bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := s.Store.Manager().GetBatch(r.Context(), r.PathValue("id"))
		if err != nil {
			s.managerError(w, "get batch", err)
			return
		}
		j, err := s.Manager.Queue(r.Context(), s.Runner, b.ID, undo)
		if err != nil {
			s.managerError(w, "queue batch", err)
			return
		}
		p := principal(r)
		verb := "applied"
		if undo {
			verb = "undid"
		}
		s.Activity.Add(r.Context(), p.User.ID, "info", "manager."+b.Kind, p.User.Username+" "+verb+" a "+b.Kind+" of the library's files",
			map[string]any{"batch": b.ID, "library": b.LibraryID})
		writeJSON(w, http.StatusAccepted, jobs.View(j))
	}
}

func (s *server) discardBatch(w http.ResponseWriter, r *http.Request) {
	if err := s.Manager.Discard(r.Context(), r.PathValue("id")); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusConflict, "wrong_state", "only a plan that was never applied can be discarded")
			return
		}
		s.internalError(w, "discard", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── reports ──────────────────────────────────────────────────────────────

func (s *server) libraryReports(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	opt := manager.ReportOptions{SubtitleLanguage: q.Get("subtitleLanguage")}
	if len(opt.SubtitleLanguage) > 3 {
		writeError(w, http.StatusBadRequest, "bad_request", "subtitleLanguage is a 2 or 3 letter code")
		return
	}
	if v := q.Get("minHeight"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 100 || n > 4320 {
			writeError(w, http.StatusBadRequest, "bad_request", "minHeight must be 100 to 4320")
			return
		}
		opt.MinHeight = n
	}
	note := ""
	if q.Get("episodes") == "true" {
		if c, _, _ := s.Metadata.Client(r.Context()); c != nil {
			opt.Guide = s.Manager.Guide
		} else {
			note = "Missing episodes need a TMDb key."
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	out, err := manager.Reports(ctx, s.Store, r.PathValue("id"), principal(r).User.ID, opt)
	if err != nil {
		s.managerError(w, "reports", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reports": out, "note": note})
}

// ── duplicates ───────────────────────────────────────────────────────────

// duplicates lists every title the server has more than once, with each
// copy's path and what differs. Muncher never removes a copy: this is for
// the admin to look at.
func (s *server) duplicates(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	groups, err := manager.Duplicates(ctx, s.Store)
	if err != nil {
		s.managerError(w, "duplicates", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": groups})
}

// itemCopies compares the copies of one movie or episode; null when it has
// one.
func (s *server) itemCopies(w http.ResponseWriter, r *http.Request) {
	g, ok, err := manager.ItemCopies(r.Context(), s.Store, r.PathValue("id"))
	if err != nil {
		s.managerError(w, "item copies", err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"group": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"group": g})
}

// ── bulk edit ────────────────────────────────────────────────────────────

func (s *server) bulkEdit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ItemIDs []string `json:"itemIds"`
		metadata.BulkChange
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.ItemIDs) == 0 || len(req.ItemIDs) > 1000 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "choose 1 to 1000 titles")
		return
	}
	for _, f := range req.Unlock {
		if !slices.Contains(domain.EditableFields, f) {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "unknown field "+f)
			return
		}
	}
	for _, g := range append(append([]string{}, req.AddGenres...), req.RemoveGenres...) {
		if len([]rune(g)) > 60 {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "genre names are at most 60 characters")
			return
		}
	}
	n, err := s.Metadata.BulkEdit(r.Context(), req.ItemIDs, req.BulkChange)
	if err != nil {
		s.metadataError(w, "bulk edit", err)
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "item.bulk_edit", p.User.Username+" edited "+strconv.Itoa(n)+" titles at once", nil)
	writeJSON(w, http.StatusOK, map[string]any{"updated": n})
}

// ── subtitles ────────────────────────────────────────────────────────────

func (s *server) subtitleSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.Manager.LoadSubtitleSettings(r.Context())
	if err != nil {
		s.internalError(w, "subtitle settings", err)
		return
	}
	langs := st.Languages
	if langs == nil {
		langs = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"hasKey": st.APIKey != "", "username": st.Username, "hasPassword": st.Password != "", "languages": langs})
}

func (s *server) putSubtitleSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		APIKey    *string  `json:"apiKey"` // absent: keep
		Username  string   `json:"username"`
		Password  *string  `json:"password"` // absent: keep
		Languages []string `json:"languages"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	st, err := s.Manager.LoadSubtitleSettings(r.Context())
	if err != nil {
		s.internalError(w, "subtitle settings", err)
		return
	}
	if req.APIKey != nil {
		st.APIKey = strings.TrimSpace(*req.APIKey)
	}
	if req.Password != nil {
		st.Password = *req.Password
	}
	st.Username = strings.TrimSpace(req.Username)
	st.Languages = nil
	for _, l := range req.Languages {
		l = strings.ToLower(strings.TrimSpace(l))
		if len(l) < 2 || len(l) > 3 || strings.Trim(l, "abcdefghijklmnopqrstuvwxyz") != "" {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "languages are 2 or 3 letter codes")
			return
		}
		st.Languages = append(st.Languages, l)
	}
	if len(st.APIKey) > 200 || len(st.Username) > 100 || len(st.Password) > 200 || len(st.Languages) > 10 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "too long")
		return
	}
	if err := s.Manager.SaveSubtitleSettings(r.Context(), st); err != nil {
		s.internalError(w, "save subtitle settings", err)
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "settings.subtitles", "Subtitle download settings changed by "+p.User.Username, nil)
	s.subtitleSettings(w, r)
}

// subtitleTarget finds the file and the ids to search subtitles for.
func (s *server) subtitleTarget(r *http.Request) (*domain.Item, *domain.MediaFile, manager.SubtitleQuery, error) {
	ctx := r.Context()
	var q manager.SubtitleQuery
	it, err := s.Store.Items().Get(ctx, r.PathValue("id"))
	if err != nil {
		return nil, nil, q, err
	}
	if !it.Kind.Playable() {
		return nil, nil, q, errors.New("subtitles are for movies and episodes")
	}
	versions, err := s.Store.Media().ListVersions(ctx, it.ID)
	if err != nil {
		return nil, nil, q, err
	}
	var file *domain.MediaFile
	for _, v := range versions {
		files, err := s.Store.Media().ListFilesByVersion(ctx, v.ID)
		if err != nil {
			return nil, nil, q, err
		}
		for _, f := range files {
			if f.MissingSince == nil && file == nil {
				file = f
			}
		}
	}
	if file == nil {
		return nil, nil, q, db.ErrNotFound
	}
	real, _, err := s.safeFile(r, file.ID)
	if err != nil {
		return nil, nil, q, db.ErrNotFound
	}
	if h, err := manager.MovieHash(real); err == nil {
		q.MovieHash = h
	}
	if it.Kind == domain.ItemEpisode {
		if ids, err := s.Store.Metadata().ExternalIDs(ctx, it.ShowID); err == nil {
			q.ParentTMDbID = ids["tmdb"]
		}
		if it.ParentIndexNumber != nil && it.IndexNumber != nil {
			q.Season, q.Episode = *it.ParentIndexNumber, *it.IndexNumber
		}
	} else if ids, err := s.Store.Metadata().ExternalIDs(ctx, it.ID); err == nil {
		q.TMDbID = ids["tmdb"]
	}
	return it, file, q, nil
}

func (s *server) searchSubtitles(w http.ResponseWriter, r *http.Request) {
	client, st, err := s.Manager.Subtitles(r.Context())
	if err != nil {
		s.managerError(w, "subtitles", err)
		return
	}
	_, _, q, err := s.subtitleTarget(r)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "no file to find subtitles for")
		} else {
			writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		}
		return
	}
	q.Languages = st.Languages
	if l := r.URL.Query().Get("language"); l != "" {
		if len(l) > 3 {
			writeError(w, http.StatusBadRequest, "bad_request", "language is a 2 or 3 letter code")
			return
		}
		q.Languages = []string{l}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, err := client.Search(ctx, q)
	if err != nil {
		s.managerError(w, "search subtitles", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) downloadSubtitle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FileID   int64  `json:"fileId"`
		Language string `json:"language"`
		Forced   bool   `json:"forced"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.FileID <= 0 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "fileId is required")
		return
	}
	client, _, err := s.Manager.Subtitles(r.Context())
	if err != nil {
		s.managerError(w, "subtitles", err)
		return
	}
	it, file, _, err := s.subtitleTarget(r)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no file to save subtitles for")
		return
	}
	lib, err := s.Store.Libraries().Get(r.Context(), file.LibraryID)
	if err != nil {
		s.internalError(w, "library", err)
		return
	}
	if lib.WriteMode != "managed" {
		s.managerError(w, "subtitles", manager.ErrNotManaged)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	data, err := client.Download(ctx, req.FileID, req.Language)
	if err != nil {
		s.managerError(w, "download subtitle", err)
		return
	}
	plan, err := manager.PlanSubtitle(r.Context(), s.Store, file, it.ID, req.Language, req.Forced, data, s.Manager.StageDir, principal(r).User.ID)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	if err := plan.Save(r.Context(), s.Store); err != nil {
		s.internalError(w, "save plan", err)
		return
	}
	if _, err := s.Manager.Queue(r.Context(), s.Runner, plan.Batch.ID, false); err != nil {
		s.managerError(w, "queue", err)
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "manager.subtitles", p.User.Username+" downloaded "+req.Language+" subtitles for "+it.Title,
		map[string]any{"batch": plan.Batch.ID, "item": it.ID})
	writeJSON(w, http.StatusAccepted, map[string]any{"batchId": plan.Batch.ID})
}
