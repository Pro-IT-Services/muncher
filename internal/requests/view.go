package requests

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/metadata"
)

// RequestView is a request as the API shows it.
type RequestView struct {
	ID            string              `json:"id"`
	MediaType     string              `json:"mediaType"`
	TmdbID        int                 `json:"tmdbId"`
	TvdbID        *int                `json:"tvdbId,omitempty"`
	ImdbID        string              `json:"imdbId,omitempty"`
	Title         string              `json:"title"`
	Year          *int                `json:"year,omitempty"`
	PosterURL     string              `json:"posterUrl,omitempty"`
	Is4K          bool                `json:"is4k"`
	Status        string              `json:"status"`
	Note          string              `json:"note,omitempty"`
	RequestedBy   *UserRef            `json:"requestedBy,omitempty"`
	DecidedAt     *time.Time          `json:"decidedAt,omitempty"`
	DeclineReason string              `json:"declineReason,omitempty"`
	ItemID        string              `json:"itemId,omitempty"` // when the viewer may see it
	Seasons       []SeasonStatus      `json:"seasons,omitempty"`
	Progress      *ProgressView       `json:"progress,omitempty"`
	TargetID      string              `json:"targetId,omitempty"` // admins only
	TargetOptions any                 `json:"targetOptions,omitempty"`
	History       []FulfilmentHistory `json:"history,omitempty"` // admins only
	CreatedAt     time.Time           `json:"createdAt"`
	UpdatedAt     time.Time           `json:"updatedAt"`
	AvailableAt   *time.Time          `json:"availableAt,omitempty"`
}

// UserRef names a user.
type UserRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// SeasonStatus is one requested season.
type SeasonStatus struct {
	Number int    `json:"number"`
	Status string `json:"status"`
}

// ProgressView is what the target last said about a request.
type ProgressView struct {
	Target    string     `json:"target,omitempty"`
	State     string     `json:"state"`
	Detail    string     `json:"detail,omitempty"`
	Error     string     `json:"error,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
}

// FulfilmentHistory is one hand-over, for admins.
type FulfilmentHistory struct {
	At          time.Time `json:"at"`
	Target      string    `json:"target"`
	ExternalRef string    `json:"externalRef,omitempty"`
	State       string    `json:"state"`
	Detail      string    `json:"detail,omitempty"`
	Error       string    `json:"error,omitempty"`
}

// View turns a stored request into what viewer may see of it.
func (s *Service) View(ctx context.Context, r *domain.Request, viewer *domain.User) (*RequestView, error) {
	admin := viewer.Role.IsAdmin()
	v := &RequestView{ID: r.ID, MediaType: r.MediaType, TmdbID: r.TmdbID, TvdbID: r.TvdbID, ImdbID: r.ImdbID, Title: r.Title,
		Year: r.Year, Is4K: r.Is4K, Status: r.Status, Note: r.Note, DecidedAt: r.DecidedAt, DeclineReason: r.DeclineReason,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, AvailableAt: r.AvailableAt}
	if r.PosterPath != "" {
		v.PosterURL = metadata.TMDbImage("w342", r.PosterPath)
	}
	if r.RequestedBy != "" {
		v.RequestedBy = &UserRef{r.RequestedBy, r.RequesterName}
	}
	for _, se := range r.Seasons {
		v.Seasons = append(v.Seasons, SeasonStatus{se.Number, se.Status})
	}
	if r.ItemID != "" {
		if vis, err := s.Store.Items().Visible(ctx, viewer.ID, r.ItemID); err != nil {
			return nil, err
		} else if vis {
			v.ItemID = r.ItemID
		}
	}
	fs, err := s.Store.Requests().Fulfilments(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	if n := len(fs); n > 0 {
		f := fs[n-1]
		v.Progress = &ProgressView{State: f.State, Detail: f.Detail, CheckedAt: f.LastCheckedAt}
		if admin {
			v.Progress.Target, v.Progress.Error = f.TargetName, f.LastError
		}
	}
	if admin {
		v.TargetID = r.TargetID
		if r.TargetOptions != "" && r.TargetOptions != "{}" {
			v.TargetOptions = jsonRaw(r.TargetOptions)
		}
		for _, f := range fs {
			v.History = append(v.History, FulfilmentHistory{At: f.CreatedAt, Target: f.TargetName, ExternalRef: f.ExternalRef,
				State: f.State, Detail: f.Detail, Error: f.LastError})
		}
	}
	return v, nil
}

// List returns the requests viewer may see: their own, or (admins) everyone's.
func (s *Service) List(ctx context.Context, viewer *domain.User, f domain.RequestFilter) ([]*RequestView, int64, error) {
	if !viewer.Role.IsAdmin() {
		f.UserID = viewer.ID
	}
	list, err := s.Store.Requests().List(ctx, f)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.Store.Requests().Count(ctx, f)
	if err != nil {
		return nil, 0, err
	}
	out := make([]*RequestView, 0, len(list))
	for _, r := range list {
		v, err := s.View(ctx, r, viewer)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, v)
	}
	return out, total, nil
}

// Get returns one request if viewer may see it.
func (s *Service) Get(ctx context.Context, viewer *domain.User, id string) (*RequestView, error) {
	r, err := s.Store.Requests().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !viewer.Role.IsAdmin() && r.RequestedBy != viewer.ID {
		return nil, db.ErrNotFound
	}
	return s.View(ctx, r, viewer)
}
