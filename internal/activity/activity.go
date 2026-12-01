// Package activity records entries in the activity log and announces them on
// the event bus.
package activity

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/events"
)

// Log writes activity entries.
type Log struct {
	store db.Store
	bus   *events.Bus
	log   *slog.Logger
}

// New returns an activity log.
func New(store db.Store, bus *events.Bus, log *slog.Logger) *Log {
	return &Log{store: store, bus: bus, log: log}
}

// Add stores an entry and publishes it. Failures are logged, not returned:
// losing an activity entry must never fail the action it describes.
func (l *Log) Add(ctx context.Context, userID, severity, kind, message string, data map[string]any) {
	a := &domain.Activity{
		ID: db.NewID(), At: db.Now(), UserID: userID, Severity: severity, Kind: kind, Message: message, Data: "{}",
	}
	if len(data) > 0 {
		if b, err := json.Marshal(data); err == nil {
			a.Data = string(b)
		}
	}
	if err := l.store.Activity().Add(ctx, a); err != nil {
		l.log.Warn("could not write activity log", "kind", kind, "err", err)
		return
	}
	l.Published(a)
}

// Published announces an entry that was stored elsewhere (inside a transaction).
func (l *Log) Published(a *domain.Activity) {
	if l.bus != nil {
		l.bus.Publish(events.Event{Type: "activity.added", Data: View(a), AdminOnly: true})
	}
}

// ActivityView is the API and event representation of an entry.
type ActivityView struct {
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	UserID   string    `json:"userId,omitempty"`
	Severity string    `json:"severity"`
	Kind     string    `json:"kind"`
	Message  string    `json:"message"`
}

// View converts an entry for the API.
func View(a *domain.Activity) ActivityView {
	return ActivityView{ID: a.ID, At: a.At, UserID: a.UserID, Severity: a.Severity, Kind: a.Kind, Message: a.Message}
}
