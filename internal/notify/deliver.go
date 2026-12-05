package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/events"
	"muncher/internal/jobs"
)

// Job kinds.
const (
	KindDeliver  = "notify.deliver"  // one message over one channel
	KindAnnounce = "notify.announce" // an announcement to its audience
)

type ctxKey struct{}

// inAppOnly marks a context whose notifications are stored but not sent over
// the channels (used for reports about the channels failing).
func inAppOnly(ctx context.Context) context.Context { return context.WithValue(ctx, ctxKey{}, true) }

func isInAppOnly(ctx context.Context) bool { v, _ := ctx.Value(ctxKey{}).(bool); return v }

// deliverJob is the payload of a delivery. The recipient's address is not in
// it: it is read when the job runs, so a changed address or a withdrawn
// choice applies to what is still queued.
type deliverJob struct {
	ChannelID string `json:"channelId"`
	UserID    string `json:"userId,omitempty"` // empty on a shared channel
	Event     string `json:"event"`
	Title     string `json:"title"`
	Body      string `json:"body,omitempty"`
	Link      string `json:"link,omitempty"`
	Queued    int64  `json:"queued,omitempty"`   // unix ms when first queued
	Reserved  bool   `json:"reserved,omitempty"` // a send slot was reserved; the limiter is not asked again
}

const (
	deliverAttempts = 5
	// maxQueueAge is how long a message may wait for a free send slot on a
	// busy channel before it is dropped with a report to the admins.
	maxQueueAge = 24 * time.Hour
)

func (s *Service) outgoing() bool { return s.Runner != nil && s.Box != nil }

// Register adds the job kinds.
func (s *Service) Register(run *jobs.Runner) {
	run.Register(KindDeliver, jobs.KindConfig{
		Concurrency: 4,
		Timeout:     2 * time.Minute,
		Handler: func(ctx context.Context, j *domain.Job, _ *jobs.Progress) error {
			var p deliverJob
			if err := json.Unmarshal([]byte(j.Payload), &p); err != nil {
				return jobs.Permanent(err)
			}
			return s.deliver(ctx, p)
		},
	})
	run.Register(KindAnnounce, jobs.KindConfig{
		Timeout: 10 * time.Minute,
		Handler: func(ctx context.Context, j *domain.Job, _ *jobs.Progress) error {
			var p announceJob
			if err := json.Unmarshal([]byte(j.Payload), &p); err != nil {
				return jobs.Permanent(err)
			}
			return s.fanAnnouncement(ctx, p)
		},
	})
}

func (s *Service) enqueue(ctx context.Context, p deliverJob, at time.Time) {
	_, _, err := s.Runner.Enqueue(ctx, KindDeliver, p, jobs.Options{MaxAttempts: deliverAttempts, RunAt: at})
	if err != nil {
		s.warn("queue a notification", err)
	}
}

// queuePersonal queues a stored notification for the channels its person
// chose for that kind of event.
func (s *Service) queuePersonal(ctx context.Context, userID, kind, title, body, link string) {
	if !s.outgoing() || isInAppOnly(ctx) {
		return
	}
	prefs, err := s.Store.Channels().Prefs(ctx, userID)
	if err != nil {
		if !errors.Is(err, db.ErrNotFound) {
			s.warn("reading notification choices", err)
		}
		return
	}
	var routes map[string][]string
	if json.Unmarshal([]byte(prefs.Routes), &routes) != nil {
		return
	}
	for _, id := range routes[kind] {
		ch, err := s.Store.Channels().Get(ctx, id)
		if err != nil || !ch.Enabled || Shared(ch.Kind) || !slices.Contains(channelEvents(ch), kind) {
			continue
		}
		if ch.Kind == domain.ChannelSMTP && !prefs.EmailVerified {
			continue
		}
		s.enqueue(ctx, deliverJob{ChannelID: id, UserID: userID, Event: kind, Title: title, Body: body, Link: link}, time.Time{})
	}
}

// queueShared queues an event for every shared channel that carries it.
func (s *Service) queueShared(ctx context.Context, kind, title, body string) {
	if !s.outgoing() || isInAppOnly(ctx) {
		return
	}
	list, err := s.Store.Channels().List(ctx)
	if err != nil {
		s.warn("listing channels", err)
		return
	}
	for _, ch := range list {
		if ch.Enabled && Shared(ch.Kind) && slices.Contains(channelEvents(ch), kind) {
			s.enqueue(ctx, deliverJob{ChannelID: ch.ID, Event: kind, Title: title, Body: body}, time.Time{})
		}
	}
}

// mayHear applies the access rules once more when the message is about to
// go out: what the notification points at must still be visible to the
// person. People who lost access since it was queued hear nothing.
func (s *Service) mayHear(ctx context.Context, u *domain.User, link string) (bool, error) {
	switch {
	case strings.HasPrefix(link, "/item/"):
		return s.Store.Items().Visible(ctx, u.ID, strings.TrimPrefix(link, "/item/"))
	case strings.HasPrefix(link, "/library/"):
		if u.Role.IsAdmin() {
			return true, nil
		}
		return s.Store.Users().LibraryVisible(ctx, u.ID, strings.TrimPrefix(link, "/library/"))
	case strings.HasPrefix(link, "/issues/"):
		i, err := s.Store.Issues().Get(ctx, strings.TrimPrefix(link, "/issues/"))
		if errors.Is(err, db.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if u.Role.IsAdmin() {
			return true, nil
		}
		if i.ReportedBy != u.ID {
			return false, nil
		}
		return s.Store.Items().Visible(ctx, u.ID, i.ItemID)
	}
	return true, nil
}

// deliver is the job: check, rate-limit, send, remember how it went.
func (s *Service) deliver(ctx context.Context, p deliverJob) error {
	ch, err := s.Store.Channels().Get(ctx, p.ChannelID)
	if errors.Is(err, db.ErrNotFound) {
		return nil // removed since it was queued
	}
	if err != nil {
		return err
	}
	if !ch.Enabled || !slices.Contains(channelEvents(ch), p.Event) {
		return nil
	}
	m := Message{Event: p.Event, Title: p.Title, Body: p.Body}
	if !Shared(ch.Kind) {
		u, err := s.Store.Users().Get(ctx, p.UserID)
		if errors.Is(err, db.ErrNotFound) || (err == nil && u.Disabled) {
			return nil
		}
		if err != nil {
			return err
		}
		if isAdminKind(p.Event) && !u.Role.IsAdmin() {
			return nil
		}
		prefs, err := s.Store.Channels().Prefs(ctx, u.ID)
		if errors.Is(err, db.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		var routes map[string][]string
		if json.Unmarshal([]byte(prefs.Routes), &routes) != nil || !slices.Contains(routes[p.Event], ch.ID) {
			return nil // changed their mind
		}
		ok, err := s.mayHear(ctx, u, p.Link)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		m.Email, m.Topic = prefs.Email, prefs.NtfyTopic
		if ch.Kind == domain.ChannelSMTP && !prefs.EmailVerified {
			return nil // nothing goes to an address that was not confirmed
		}
		if (ch.Kind == domain.ChannelSMTP && m.Email == "") || (ch.Kind == domain.ChannelNtfy && m.Topic == "") {
			return nil // nowhere to send it
		}
	}
	if !p.Reserved {
		if p.Queued == 0 {
			p.Queued = s.clock().UnixMilli()
		}
		slot := s.reserve(ch.ID, true)
		if slot.After(s.clock()) {
			if slot.Sub(time.UnixMilli(p.Queued)) > maxQueueAge {
				s.unreserve(ch.ID, slot)
				return jobs.Permanent(fmt.Errorf("channel %q: too many messages; this one would have waited more than a day for the hourly limit", ch.Name))
			}
			p.Reserved = true
			s.enqueue(ctx, p, slot)
			return nil
		}
	}
	return s.sendAndRecord(ctx, ch, m)
}

// sendAndRecord sends and remembers how it went on the channel. A failure
// that trying again cannot fix is permanent.
func (s *Service) sendAndRecord(ctx context.Context, ch *domain.NotifyChannel, m Message) error {
	err := s.attempt(ctx, ch, m)
	if err == nil {
		return nil
	}
	var se *sendError
	again := errors.As(err, &se) && se.retry
	err = fmt.Errorf("channel %q: %s", ch.Name, err.Error())
	if !again {
		return jobs.Permanent(err)
	}
	return err
}

func (s *Service) attempt(ctx context.Context, ch *domain.NotifyChannel, m Message) error {
	t, err := s.target(ch)
	if err == nil {
		err = s.transmit(ctx, t, m)
	}
	status := "ok"
	if err != nil {
		status = clip(err.Error(), 300)
	}
	if serr := s.Store.Channels().SetStatus(context.WithoutCancel(ctx), ch.ID, status, db.Now()); serr != nil {
		s.warn("saving channel status", serr)
	}
	return err
}

func (s *Service) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// reserve gives a send slot on a channel: now when fewer than RatePerHour
// slots fall in the last hour, otherwise the first moment the hour allows
// one more. Slots are handed out in order, so a flood spreads over the
// coming hours instead of coming back all at once. With commit false it only
// says when the next slot would be.
func (s *Service) reserve(id string, commit bool) time.Time {
	max := s.RatePerHour
	if max <= 0 {
		max = 300
	}
	now := s.clock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rate == nil {
		s.rate = map[string][]time.Time{}
	}
	hits := s.rate[id]
	for len(hits) > 0 && now.Sub(hits[0]) >= time.Hour {
		hits = hits[1:]
	}
	slot := now
	if len(hits) >= max {
		slot = hits[len(hits)-max].Add(time.Hour)
	}
	if n := len(hits); n > 0 && hits[n-1].After(slot) {
		slot = hits[n-1]
	}
	if slot.Before(now) {
		slot = now
	}
	if commit {
		hits = append(hits, slot)
	}
	s.rate[id] = hits
	return slot
}

// unreserve gives a slot back (a message dropped for age does not use it).
func (s *Service) unreserve(id string, slot time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hits := s.rate[id]
	for i := len(hits) - 1; i >= 0; i-- {
		if hits[i].Equal(slot) {
			s.rate[id] = append(hits[:i:i], hits[i+1:]...)
			return
		}
	}
}

// TestChannel sends a test message over a channel now (not as a job), so
// the admin sees the answer. On a personal channel it goes to the admin's
// own address or topic.
func (s *Service) TestChannel(ctx context.Context, id string, by *domain.User) error {
	ch, err := s.Store.Channels().Get(ctx, id)
	if err != nil {
		return err
	}
	m := Message{Event: "test", Title: "Muncher test message", Body: "If you can read this, the channel works."}
	if !Shared(ch.Kind) {
		prefs, err := s.Store.Channels().Prefs(ctx, by.ID)
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			return err
		}
		if prefs != nil {
			m.Email, m.Topic = prefs.Email, prefs.NtfyTopic
		}
		if ch.Kind == domain.ChannelSMTP && m.Email == "" {
			return bad("enter your own e-mail address under Account first: the test goes there")
		}
		if ch.Kind == domain.ChannelSMTP && !prefs.EmailVerified {
			return bad("verify your e-mail address under Account first")
		}
		if ch.Kind == domain.ChannelNtfy && m.Topic == "" {
			return bad("enter your own ntfy topic under Account first: the test goes there")
		}
	}
	if slot := s.reserve(ch.ID, false); slot.After(s.clock()) {
		return bad("this channel has reached its hourly limit; try again in %d minutes", int(slot.Sub(s.clock()).Minutes())+1)
	}
	s.reserve(ch.ID, true)
	return s.attempt(ctx, ch, m)
}

// ── announcements ────────────────────────────────────────────────────────

// Announcement audiences.
const (
	AudienceAll      = "all"
	AudienceUsers    = "users"
	AudienceWatching = "watching"
)

// Length limits.
const (
	MaxAnnouncementTitle = 100
	MaxAnnouncementBody  = 1000
)

// "Watching now" means the person reported playback progress in the last
// watchingProgress (the player reports every few seconds, and it is recorded
// in user_item_data.last_played_at) and has a play that was never closed. The
// open-play check only guards against a progress time left over from a play
// that ended long ago: it looks at plays started within watchingOpen.
const (
	watchingProgress = 5 * time.Minute
	watchingOpen     = 12 * time.Hour
)

// AnnounceInput is an admin's message.
type AnnounceInput struct {
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Audience string   `json:"audience"`
	UserIDs  []string `json:"userIds"`
}

type announceJob struct {
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Audience string   `json:"audience"`
	UserIDs  []string `json:"userIds,omitempty"`
}

// AnnounceResult says how many people the message goes to.
type AnnounceResult struct {
	Recipients int `json:"recipients"`
	Watching   int `json:"watching"`
}

func (in *AnnounceInput) check() error {
	in.Title = cleanLine(in.Title, 1000)
	in.Body = strings.TrimSpace(in.Body)
	if in.Title == "" || len([]rune(in.Title)) > MaxAnnouncementTitle {
		return bad("write a title of 1 to %d characters", MaxAnnouncementTitle)
	}
	if len([]rune(in.Body)) > MaxAnnouncementBody {
		return bad("the message can be up to %d characters", MaxAnnouncementBody)
	}
	switch in.Audience {
	case AudienceAll, AudienceWatching:
	case AudienceUsers:
		if len(in.UserIDs) == 0 || len(in.UserIDs) > 1000 {
			return bad("choose the people to tell")
		}
	default:
		return bad("audience must be all, users or watching")
	}
	return nil
}

// recipients works out who hears an announcement: enabled accounts only.
func (s *Service) recipients(ctx context.Context, audience string, ids []string) (all []string, watching map[string]bool, err error) {
	users, err := s.Store.Users().List(ctx)
	if err != nil {
		return nil, nil, err
	}
	playing, err := s.Store.Channels().PlayingSince(ctx, db.Now().Add(-watchingProgress), db.Now().Add(-watchingOpen))
	if err != nil {
		return nil, nil, err
	}
	watching = map[string]bool{}
	for _, id := range playing {
		watching[id] = true
	}
	for _, u := range users {
		if u.Disabled {
			continue
		}
		switch audience {
		case AudienceUsers:
			if !slices.Contains(ids, u.ID) {
				continue
			}
		case AudienceWatching:
			if !watching[u.ID] {
				continue
			}
		}
		all = append(all, u.ID)
	}
	return all, watching, nil
}

// Announce queues an announcement and says how many people it reaches. The
// fan-out is a job: each person gets a notification (and a banner when they
// are playing), and the channels they chose send it on.
func (s *Service) Announce(ctx context.Context, in AnnounceInput) (*AnnounceResult, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	if s.Runner == nil {
		return nil, errors.New("announcements are not available on this server")
	}
	all, watching, err := s.recipients(ctx, in.Audience, in.UserIDs)
	if err != nil {
		return nil, err
	}
	res := &AnnounceResult{Recipients: len(all)}
	for _, id := range all {
		if watching[id] {
			res.Watching++
		}
	}
	if len(all) == 0 {
		return res, nil
	}
	_, _, err = s.Runner.Enqueue(ctx, KindAnnounce, announceJob{Title: in.Title, Body: in.Body, Audience: in.Audience, UserIDs: in.UserIDs},
		jobs.Options{MaxAttempts: 3})
	return res, err
}

func (s *Service) fanAnnouncement(ctx context.Context, p announceJob) error {
	all, watching, err := s.recipients(ctx, p.Audience, p.UserIDs)
	if err != nil {
		return err // nobody has been told yet, so trying again is safe
	}
	for _, id := range all {
		n, err := s.send(ctx, id, KindAnnouncement, p.Title, p.Body, "")
		if err != nil {
			s.warn("announce to one person", err)
			continue
		}
		if watching[id] && s.Bus != nil {
			s.Bus.Publish(events.Event{Type: "announcement", UserID: id,
				Data: map[string]string{"id": n.ID, "title": p.Title, "body": p.Body}})
		}
	}
	if p.Audience == AudienceAll {
		s.queueShared(ctx, KindAnnouncement, p.Title, p.Body)
	}
	return nil
}
