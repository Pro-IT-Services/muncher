// Package events is the in-process event bus. Modules publish state changes;
// the API streams them to signed-in clients so pages update live.
package events

import (
	"sync"
	"sync/atomic"
	"time"
)

// Event is one state change.
type Event struct {
	Type string    `json:"type"`
	At   time.Time `json:"at"`
	Data any       `json:"data,omitempty"`

	// UserID limits delivery to one user (admins included only if it is them).
	UserID string `json:"-"`
	// AdminOnly limits delivery to owners and admins.
	AdminOnly bool `json:"-"`
	// LibraryID limits delivery to admins and users who can see the
	// library (checked by the event stream).
	LibraryID string `json:"-"`
}

// VisibleTo reports whether a user may receive the event.
func (e Event) VisibleTo(userID string, admin bool) bool {
	if e.UserID != "" {
		return e.UserID == userID
	}
	if e.AdminOnly {
		return admin
	}
	return true
}

// Bus fans events out to subscribers. Publish never blocks: a subscriber that
// falls behind loses events and is told to resynchronise.
type Bus struct {
	mu   sync.RWMutex
	subs map[*Sub]struct{}
}

// New returns an empty bus.
func New() *Bus { return &Bus{subs: map[*Sub]struct{}{}} }

// Sub is one subscription.
type Sub struct {
	C       <-chan Event
	c       chan Event
	bus     *Bus
	dropped atomic.Bool
	once    sync.Once
}

// Subscribe returns a subscription with the given buffer size.
func (b *Bus) Subscribe(buffer int) *Sub {
	c := make(chan Event, buffer)
	s := &Sub{C: c, c: c, bus: b}
	b.mu.Lock()
	b.subs[s] = struct{}{}
	b.mu.Unlock()
	return s
}

// Close ends the subscription and closes its channel.
func (s *Sub) Close() {
	s.once.Do(func() {
		s.bus.mu.Lock()
		delete(s.bus.subs, s)
		close(s.c)
		s.bus.mu.Unlock()
	})
}

// TakeDropped reports whether events were dropped since the last call.
func (s *Sub) TakeDropped() bool { return s.dropped.Swap(false) }

// Publish delivers e to every subscriber that has room.
func (b *Bus) Publish(e Event) {
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for s := range b.subs {
		select {
		case s.c <- e:
		default:
			s.dropped.Store(true)
		}
	}
}

// Subscribers returns the number of active subscriptions.
func (b *Bus) Subscribers() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs)
}
