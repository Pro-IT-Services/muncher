// Package notify sends in-app notifications: new titles to everyone allowed
// to see them, and problems (failed background tasks, unreachable library
// folders) to admins. Notifications are stored and pushed live.
package notify

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"muncher/internal/activity"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/events"
	"muncher/internal/jobs"
	"muncher/internal/secrets"
)

// Kinds.
const (
	KindNewTitles = "library.new"
	KindWatchlist = "watchlist.arrived"
	// KindProblem is a fault of the server itself (a failed task, a folder
	// that cannot be reached). Nothing a person wrote is in it, so it may be
	// sent to shared channels too.
	KindProblem = "server.problem"
	// The admin-only kinds carry what people wrote or titles of the library
	// (new requests, reported issues, duplicates). They reach admins by app
	// and by their own channels, never a shared channel.
	KindAdminRequest = "admin.request"
	KindAdminIssue   = "admin.issue"
	KindAdminLibrary = "admin.library"
)

// isAdminKind reports whether only admins may receive a kind.
func isAdminKind(kind string) bool {
	switch kind {
	case KindProblem, KindAdminRequest, KindAdminIssue, KindAdminLibrary:
		return true
	}
	return false
}

// Keep is how long notifications are kept.
const Keep = 60 * 24 * time.Hour

// View is a notification for the API and live events.
type View struct {
	ID        string     `json:"id"`
	Kind      string     `json:"kind"`
	Title     string     `json:"title"`
	Body      string     `json:"body,omitempty"`
	Link      string     `json:"link,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	ReadAt    *time.Time `json:"readAt,omitempty"`
}

// ToView converts a stored notification.
func ToView(n *domain.Notification) View {
	return View{n.ID, n.Kind, n.Title, n.Body, n.Link, n.CreatedAt, n.ReadAt}
}

// Service sends notifications.
type Service struct {
	Store db.Store
	Bus   *events.Bus
	Log   *slog.Logger
	// Box and Runner turn on outgoing channels (e-mail, ntfy, ...): secrets
	// are kept with Box and every send is a job of Runner.
	Box    *secrets.Box
	Runner *jobs.Runner
	// TLS is the base TLS setup for outgoing connections (tests add their own CA).
	TLS *tls.Config
	// RatePerHour caps what one channel sends (default 300).
	RatePerHour int

	mu       sync.Mutex
	verifyMu sync.Mutex             // one code check, code send or prefs save at a time
	recent   map[string]time.Time   // admin alerts already sent, by text
	rate     map[string][]time.Time // send slots per channel, past and reserved
	now      func() time.Time       // the clock; tests replace it

	arrivals singleflight.Group // watchlist passes, by person ("" for everyone)
}

// Send stores a notification for one user, pushes it to their open pages
// and queues it for the channels they chose.
func (s *Service) Send(ctx context.Context, userID, kind, title, body, link string) error {
	_, err := s.send(ctx, userID, kind, title, body, link)
	return err
}

func (s *Service) send(ctx context.Context, userID, kind, title, body, link string) (*domain.Notification, error) {
	n := &domain.Notification{UserID: userID, Kind: kind, Title: title, Body: body, Link: link}
	if err := s.Store.Notifications().Add(ctx, n); err != nil {
		return nil, err
	}
	if s.Bus != nil {
		s.Bus.Publish(events.Event{Type: "notification", Data: ToView(n), UserID: userID})
	}
	s.queuePersonal(ctx, userID, kind, title, body, link)
	return n, nil
}

// ToAdmins tells every enabled admin about a fault of the server, at most
// once an hour for the same text. It also goes to the shared channels that
// carry server alerts.
func (s *Service) ToAdmins(ctx context.Context, title, body, link string) {
	s.ToAdminsKind(ctx, KindProblem, title, body, link)
}

// ToAdminsKind is ToAdmins for one of the admin kinds. Only KindProblem
// reaches shared channels.
func (s *Service) ToAdminsKind(ctx context.Context, kind, title, body, link string) {
	s.mu.Lock()
	if s.recent == nil {
		s.recent = map[string]time.Time{}
	}
	key := kind + "\x00" + title + "\x00" + body
	if t, ok := s.recent[key]; ok && time.Since(t) < time.Hour {
		s.mu.Unlock()
		return
	}
	s.recent[key] = time.Now()
	s.mu.Unlock()
	users, err := s.Store.Users().List(ctx)
	if err != nil {
		s.warn("listing admins", err)
		return
	}
	for _, u := range users {
		if u.Role.IsAdmin() && !u.Disabled {
			if err := s.Send(ctx, u.ID, kind, title, body, link); err != nil {
				s.warn("notify admin", err)
			}
		}
	}
	if kind == KindProblem {
		s.queueShared(ctx, KindProblem, title, body)
	}
}

func (s *Service) warn(msg string, err error) {
	if s.Log != nil {
		s.Log.Warn(msg, "err", err)
	}
}

// WatchlistArrivals links watchlist entries whose TMDb title is now in a
// library the person may see, and tells the person. Titles in libraries
// they cannot open, or above their age limit, stay waiting and are not
// announced.
//
// With a userID only that person's entries are looked at (what a page load
// does); with "" everyone's are (after a scan). Passes for the same person
// that overlap run once.
func (s *Service) WatchlistArrivals(ctx context.Context, userID string) error {
	// The pass belongs to every caller waiting on it: one caller going away
	// must not stop it.
	pass := context.WithoutCancel(ctx)
	_, err, _ := s.arrivals.Do(userID, func() (any, error) {
		pass, cancel := context.WithTimeout(pass, time.Minute)
		defer cancel()
		return nil, s.linkArrivals(pass, userID)
	})
	return err
}

func (s *Service) linkArrivals(ctx context.Context, userID string) error {
	arrivals, err := s.Store.Watchlist().Arrivals(ctx, userID)
	if err != nil || len(arrivals) == 0 {
		return err
	}
	done := map[string]bool{}    // entries handled
	enabled := map[string]bool{} // people, by whether they may be told
	for _, a := range arrivals {
		if done[a.EntryID] {
			continue
		}
		ok, known := enabled[a.UserID]
		if !known {
			u, err := s.Store.Users().Get(ctx, a.UserID)
			ok = err == nil && !u.Disabled
			enabled[a.UserID] = ok
		}
		if !ok {
			continue
		}
		vis, err := s.Store.Items().Visible(ctx, a.UserID, a.ItemID)
		if err != nil {
			return err
		}
		if !vis {
			continue
		}
		done[a.EntryID] = true
		linked, err := s.Store.Watchlist().Link(ctx, a.EntryID, a.ItemID, db.Now())
		if err != nil {
			return err
		}
		if linked {
			if err := s.Send(ctx, a.UserID, KindWatchlist, "On your watchlist: "+a.Title, "It is on the server now.", "/item/"+a.ItemID); err != nil {
				return err
			}
		}
	}
	return nil
}

// NewTitles tells each user about the movies and episodes a scan added that
// they may see: one notification per user per scan.
func (s *Service) NewTitles(ctx context.Context, libraryID string, since time.Time) error {
	added, err := s.Store.Items().AddedSince(ctx, libraryID, since)
	if err != nil || len(added) == 0 {
		return err
	}
	if len(added) > 500 {
		added = added[:500] // a first scan of a big library: the summary is enough
	}
	type news struct {
		movies []string
		shows  map[string][]*domain.NewItem
		order  []string
	}
	perUser := map[string]*news{}
	showTitles := map[string]string{}
	for _, it := range added {
		viewers, err := s.Store.Items().ViewersOf(ctx, it.ID)
		if err != nil {
			return err
		}
		for _, uid := range viewers {
			n := perUser[uid]
			if n == nil {
				n = &news{shows: map[string][]*domain.NewItem{}}
				perUser[uid] = n
			}
			if it.Kind == domain.ItemEpisode && it.ShowID != "" {
				if _, ok := showTitles[it.ShowID]; !ok {
					if show, err := s.Store.Items().Get(ctx, it.ShowID); err == nil {
						showTitles[it.ShowID] = show.Title
					}
				}
				if len(n.shows[it.ShowID]) == 0 {
					n.order = append(n.order, it.ShowID)
				}
				n.shows[it.ShowID] = append(n.shows[it.ShowID], it)
			} else {
				n.movies = append(n.movies, it.Title)
			}
		}
	}
	for uid, n := range perUser {
		title, body, link := summary(n.movies, n.order, n.shows, showTitles, libraryID)
		if err := s.Send(ctx, uid, KindNewTitles, title, body, link); err != nil {
			return err
		}
	}
	return nil
}

func summary(movies, order []string, shows map[string][]*domain.NewItem, showTitles map[string]string, libraryID string) (title, body, link string) {
	link = "/library/" + libraryID
	var parts []string
	for _, id := range order {
		eps := shows[id]
		name := showTitles[id]
		if len(eps) == 1 {
			e := eps[0]
			code := ""
			if e.ParentIndexNumber != nil && e.IndexNumber != nil {
				code = fmt.Sprintf(" S%02dE%02d", *e.ParentIndexNumber, *e.IndexNumber)
			}
			parts = append(parts, fmt.Sprintf("%s%s", name, code))
		} else {
			parts = append(parts, fmt.Sprintf("%s (%d episodes)", name, len(eps)))
		}
	}
	sort.Strings(movies)
	switch {
	case len(movies) == 1 && len(order) == 0:
		return "New: " + movies[0], "", link
	case len(movies) == 0 && len(order) == 1:
		eps := shows[order[0]]
		if len(eps) == 1 {
			return "New episode: " + parts[0], eps[0].Title, "/item/" + eps[0].ID
		}
		return fmt.Sprintf("%d new episodes of %s", len(eps), showTitles[order[0]]), "", "/item/" + order[0]
	}
	var counts []string
	if len(movies) > 0 {
		counts = append(counts, plural(len(movies), "movie", "movies"))
	}
	if n := countEpisodes(shows); n > 0 {
		counts = append(counts, plural(n, "episode", "episodes"))
	}
	all := append(append([]string{}, movies...), parts...)
	if len(all) > 6 {
		all = append(all[:6], fmt.Sprintf("and %d more", len(all)-6))
	}
	return "New on the server: " + strings.Join(counts, " and "), strings.Join(all, ", "), link
}

func countEpisodes(shows map[string][]*domain.NewItem) int {
	n := 0
	for _, eps := range shows {
		n += len(eps)
	}
	return n
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Run turns events into admin alerts and removes old notifications.
func (s *Service) Run(ctx context.Context) {
	if s.Bus == nil {
		return
	}
	sub := s.Bus.Subscribe(64)
	defer sub.Close()
	prune := time.NewTicker(6 * time.Hour)
	defer prune.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-prune.C:
			if _, err := s.Store.Notifications().DeleteBefore(ctx, db.Now().Add(-Keep)); err != nil {
				s.warn("removing old notifications", err)
			}
		case e, ok := <-sub.C:
			if !ok {
				return
			}
			switch v := e.Data.(type) {
			case jobs.JobView:
				switch {
				case v.State == "failed" && (v.Kind == KindDeliver || v.Kind == KindAnnounce):
					// A send that cannot work (or ran out of tries). Not sent over
					// the channels that just failed: the admin sees it in the app.
					s.ToAdmins(inAppOnly(ctx), "A notification could not be sent", v.LastError, "/admin/channels")
				case v.State == "failed" && v.Attempts >= v.MaxAttempts:
					// Only when it has given up (no retries left).
					s.ToAdmins(ctx, "A background task failed: "+v.Kind, v.LastError, "/admin/maintenance")
				}
			case activity.ActivityView:
				if v.Kind == "library.scanned" && v.Severity == "warn" {
					s.ToAdmins(ctx, "A library folder could not be reached", v.Message, "/admin/libraries")
				}
			}
		}
	}
}
