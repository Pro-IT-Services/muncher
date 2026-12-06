package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"muncher/internal/backup"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/jobs"
)

// ── background jobs ──────────────────────────────────────────────────────

func (s *server) listJobs(w http.ResponseWriter, r *http.Request) {
	limit, ok := queryLimit(w, r, 50, 500)
	if !ok {
		return
	}
	list, err := s.Store.Jobs().List(r.Context(), limit)
	if err != nil {
		s.internalError(w, "list jobs", err)
		return
	}
	out := make([]jobs.JobView, len(list))
	for i, j := range list {
		out[i] = jobs.View(j)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) cancelJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// Imports are the owner's: other admins see their tasks but cannot stop them.
	if j, err := s.Store.Jobs().Get(r.Context(), id); err == nil && strings.HasPrefix(j.Kind, "import.") &&
		principal(r).User.Role != domain.RoleOwner {
		writeError(w, http.StatusForbidden, "forbidden", "only the owner can stop an import")
		return
	}
	err := s.Runner.Cancel(r.Context(), id)
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusConflict, "not_cancellable", "the task is not queued or running")
	case err != nil:
		s.internalError(w, "cancel job", err)
	default:
		if s.Import != nil {
			s.Import.JobCancelled(id)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// ── scheduled tasks ──────────────────────────────────────────────────────

type taskJSON struct {
	Key             string     `json:"key"`
	Description     string     `json:"description"`
	Kind            string     `json:"kind"`
	IntervalMinutes int64      `json:"intervalMinutes"`
	Enabled         bool       `json:"enabled"`
	NextRunAt       time.Time  `json:"nextRunAt"`
	LastRunAt       *time.Time `json:"lastRunAt,omitempty"`
}

func (s *server) listTasks(w http.ResponseWriter, r *http.Request) {
	stored, err := s.Store.Tasks().List(r.Context())
	if err != nil {
		s.internalError(w, "list tasks", err)
		return
	}
	out := []taskJSON{}
	for _, t := range stored {
		def, ok := s.Scheduler.Def(t.Key)
		if !ok {
			continue // a task this version no longer defines
		}
		out = append(out, taskJSON{
			Key: t.Key, Description: def.Description, Kind: def.Kind,
			IntervalMinutes: int64(t.Interval / time.Minute), Enabled: t.Enabled,
			NextRunAt: t.NextRunAt, LastRunAt: t.LastRunAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) updateTask(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	var req struct {
		IntervalMinutes *int64 `json:"intervalMinutes"`
		Enabled         *bool  `json:"enabled"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	cur, err := s.Store.Tasks().Get(r.Context(), key)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no such task")
		return
	} else if err != nil {
		s.internalError(w, "get task", err)
		return
	}
	interval, enabled := cur.Interval, cur.Enabled
	if req.IntervalMinutes != nil {
		if *req.IntervalMinutes < 1 || *req.IntervalMinutes > 60*24*366 {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "interval must be 1 minute to 1 year")
			return
		}
		interval = time.Duration(*req.IntervalMinutes) * time.Minute
	}
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	t, err := s.Scheduler.Update(r.Context(), key, interval, enabled)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no such task")
		return
	} else if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	def, _ := s.Scheduler.Def(key)
	s.Activity.Add(r.Context(), principal(r).User.ID, "info", "task.updated",
		principal(r).User.Username+" changed the schedule of "+key, nil)
	writeJSON(w, http.StatusOK, taskJSON{
		Key: t.Key, Description: def.Description, Kind: def.Kind, IntervalMinutes: int64(t.Interval / time.Minute),
		Enabled: t.Enabled, NextRunAt: t.NextRunAt, LastRunAt: t.LastRunAt,
	})
}

func (s *server) runTask(w http.ResponseWriter, r *http.Request) {
	j, err := s.Scheduler.RunNow(r.Context(), r.PathValue("key"))
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no such task")
		return
	} else if err != nil {
		s.internalError(w, "run task", err)
		return
	}
	writeJSON(w, http.StatusAccepted, jobs.View(j))
}

// ── backups ──────────────────────────────────────────────────────────────

func (s *server) listBackups(w http.ResponseWriter, r *http.Request) {
	files, err := backup.List(s.BackupDir)
	if err != nil {
		s.internalError(w, "list backups", err)
		return
	}
	writeJSON(w, http.StatusOK, files)
}

func (s *server) createBackup(w http.ResponseWriter, r *http.Request) {
	j, created, err := s.Runner.Enqueue(r.Context(), s.BackupKind,
		map[string]string{"kind": backup.KindManual}, jobs.Options{DedupeKey: "backup:manual", Priority: 10})
	if err != nil {
		s.internalError(w, "queue backup", err)
		return
	}
	if created {
		s.Activity.Add(r.Context(), principal(r).User.ID, "info", "backup.requested",
			principal(r).User.Username+" started a backup", nil)
	}
	writeJSON(w, http.StatusAccepted, jobs.View(j))
}

// downloadBackup sends a backup file. Backups contain password hashes and
// session tokens, so only the owner may download them.
func (s *server) downloadBackup(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	path, err := backup.Path(s.BackupDir, name)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusNotFound, "not_found", "no such backup")
		return
	} else if err != nil {
		s.internalError(w, "open backup", err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		s.internalError(w, "stat backup", err)
		return
	}
	s.Activity.Add(r.Context(), principal(r).User.ID, "warn", "backup.downloaded",
		principal(r).User.Username+" downloaded backup "+name, map[string]any{"ip": clientIP(r)})
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, st.ModTime(), f)
}

// ── live events (Server-Sent Events) ─────────────────────────────────────

const ssePing = 25 * time.Second

// events streams bus events the caller may see. The session is re-checked on
// every keep-alive, so a revoked device stops receiving within half a minute.
func (s *server) events(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx: do not buffer the stream
	w.WriteHeader(http.StatusOK)

	sub := s.Bus.Subscribe(256)
	defer sub.Close()
	raw, _ := tokenFrom(r)
	admin := p.User.Role.IsAdmin()

	send := func(typ string, data any) bool {
		b, err := json.Marshal(data)
		if err != nil {
			return false
		}
		if _, err := w.Write([]byte("event: " + typ + "\ndata: " + string(b) + "\n\n")); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if _, err := w.Write([]byte("retry: 3000\n\n")); err != nil {
		return
	}
	if !send("hello", map[string]any{"user": p.User.ID}) {
		return
	}
	ping := time.NewTicker(ssePing)
	defer ping.Stop()
	// Which libraries this user may see, refreshed on each keep-alive.
	visible := map[string]bool{}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.Closing:
			return
		case <-ping.C:
			np, err := s.Auth.Authenticate(r.Context(), raw)
			if err != nil {
				_ = send("signed_out", map[string]any{})
				return
			}
			if np.User.Role.IsAdmin() != admin {
				// The role changed: end the stream; the app reconnects and gets
				// what its new role may see.
				_ = send("resync", map[string]any{})
				return
			}
			// Two-factor sign-in became required: the app reloads (on
			// signed_out) and shows the setup page instead.
			if must, err := s.mustSetUpTwoFactor(r.Context(), np.User); err != nil || must {
				_ = send("signed_out", map[string]any{})
				return
			}
			clear(visible)
			if _, err := w.Write([]byte(": ping\n\n")); err != nil || rc.Flush() != nil {
				return
			}
		case e, ok := <-sub.C:
			if !ok {
				return
			}
			if sub.TakeDropped() && !send("resync", map[string]any{}) {
				return
			}
			if !e.VisibleTo(p.User.ID, admin) {
				continue
			}
			if e.LibraryID != "" && !admin {
				v, ok := visible[e.LibraryID]
				if !ok {
					v, _ = s.Store.Users().LibraryVisible(r.Context(), p.User.ID, e.LibraryID)
					visible[e.LibraryID] = v
				}
				if !v {
					continue
				}
			}
			if !send(e.Type, e.Data) {
				return
			}
		}
	}
}
