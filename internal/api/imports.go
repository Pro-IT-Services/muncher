package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/importer"
)

// Imports from Plex, Jellyfin and Emby: the owner previews what another
// media server holds, then applies it into the accounts chosen for its
// people. Both steps run as jobs. A Jellyfin or Emby API key is sent with
// each request that needs it, kept in memory only until its job starts, and
// never stored or answered.

// importRunsListed is how many runs the list shows.
const importRunsListed = 50

type importRunJSON struct {
	ID         string            `json:"id"`
	Source     string            `json:"source"`
	Label      string            `json:"label"`
	State      string            `json:"state"`
	Error      string            `json:"error,omitempty"`
	Settings   importer.Settings `json:"settings"`
	Report     json.RawMessage   `json:"report"`
	JobID      string            `json:"jobId,omitempty"`
	Progress   float64           `json:"progress"`
	CreatedBy  *inviteUserJSON   `json:"createdBy,omitempty"`
	CreatedAt  time.Time         `json:"createdAt"`
	UpdatedAt  time.Time         `json:"updatedAt"`
	FinishedAt *time.Time        `json:"finishedAt,omitempty"`
}

func (s *server) importRunJSON(r *http.Request, run *domain.ImportRun, names map[string]string) importRunJSON {
	j := importRunJSON{ID: run.ID, Source: run.SourceKind, Label: run.Label, State: run.State, Error: run.Error,
		Report: json.RawMessage("null"), JobID: run.JobID, CreatedAt: run.CreatedAt, UpdatedAt: run.UpdatedAt,
		FinishedAt: run.FinishedAt}
	_ = json.Unmarshal([]byte(run.Settings), &j.Settings)
	if run.Report != "" && json.Valid([]byte(run.Report)) {
		j.Report = json.RawMessage(run.Report)
	}
	if run.CreatedBy != "" {
		j.CreatedBy = &inviteUserJSON{ID: run.CreatedBy, Username: names[run.CreatedBy]}
	}
	switch run.State {
	case domain.ImportPreviewing, domain.ImportApplying:
		if run.JobID != "" {
			if job, err := s.Store.Jobs().Get(r.Context(), run.JobID); err == nil {
				j.Progress = job.Progress
			}
		}
	default:
		j.Progress = 1
	}
	return j
}

// usernames maps account ids to names, for showing who started a run.
func (s *server) usernames(r *http.Request) (map[string]string, error) {
	users, err := s.Store.Users().List(r.Context())
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(users))
	for _, u := range users {
		names[u.ID] = u.Username
	}
	return names, nil
}

// importError answers an error of the import service.
func (s *server) importError(w http.ResponseWriter, what string, err error) {
	var input *importer.InputError
	switch {
	case errors.As(err, &input):
		writeError(w, http.StatusUnprocessableEntity, "invalid", input.Msg)
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such import")
	case errors.Is(err, importer.ErrBusy), errors.Is(err, importer.ErrNotPreviewed), errors.Is(err, importer.ErrAnotherRunning):
		writeError(w, http.StatusConflict, "wrong_state", err.Error())
	case errors.Is(err, db.ErrConflict):
		writeError(w, http.StatusConflict, "wrong_state", importer.ErrBusy.Error())
	default:
		s.internalError(w, what, err)
	}
}

// importReady answers 503 when the server runs without imports.
func (s *server) importReady(w http.ResponseWriter) bool {
	if s.Import == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "imports are not available")
		return false
	}
	return true
}

func (s *server) listImportRuns(w http.ResponseWriter, r *http.Request) {
	if !s.importReady(w) {
		return
	}
	runs, err := s.Import.List(r.Context(), importRunsListed)
	if err != nil {
		s.importError(w, "list imports", err)
		return
	}
	names, err := s.usernames(r)
	if err != nil {
		s.internalError(w, "list users", err)
		return
	}
	out := make([]importRunJSON, len(runs))
	for i, run := range runs {
		out[i] = s.importRunJSON(r, run, names)
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": out})
}

func (s *server) getImportRun(w http.ResponseWriter, r *http.Request) {
	if !s.importReady(w) {
		return
	}
	run, err := s.Import.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.importError(w, "get import", err)
		return
	}
	s.answerImportRun(w, r, http.StatusOK, run)
}

func (s *server) answerImportRun(w http.ResponseWriter, r *http.Request, status int, run *domain.ImportRun) {
	names, err := s.usernames(r)
	if err != nil {
		s.internalError(w, "list users", err)
		return
	}
	writeJSON(w, status, s.importRunJSON(r, run, names))
}

// previewImport starts a run: its job reads the source and reports what
// it found, changing nothing.
func (s *server) previewImport(w http.ResponseWriter, r *http.Request) {
	if !s.importReady(w) {
		return
	}
	var req importer.Request
	if !decodeJSON(w, r, &req) {
		return
	}
	run, err := s.Import.Preview(r.Context(), principal(r).User.ID, req)
	if err != nil {
		s.importError(w, "start an import preview", err)
		return
	}
	s.answerImportRun(w, r, http.StatusAccepted, run)
}

// applyImport imports a previewed run into the accounts chosen for the
// source's people.
func (s *server) applyImport(w http.ResponseWriter, r *http.Request) {
	if !s.importReady(w) {
		return
	}
	var req struct {
		APIKey string            `json:"apiKey"`
		Users  map[string]string `json:"users"` // source person id → account id
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Users) > importer.MaxUsers {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "too many people")
		return
	}
	run, err := s.Import.Apply(r.Context(), principal(r).User.ID, r.PathValue("id"), req.APIKey, req.Users)
	if err != nil {
		s.importError(w, "start an import", err)
		return
	}
	s.answerImportRun(w, r, http.StatusAccepted, run)
}

// deleteImportRun removes a run that is not running; what it imported
// stays.
func (s *server) deleteImportRun(w http.ResponseWriter, r *http.Request) {
	if !s.importReady(w) {
		return
	}
	if err := s.Import.Delete(r.Context(), r.PathValue("id")); err != nil {
		s.importError(w, "delete an import", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
