// Package together runs watch-together groups: people watching the same
// title in step. The server keeps each group's play state (playing or
// paused, where, since when); members send play, pause and seek, and every
// change goes to all members over the live event stream, so each player
// can follow. A member that is loading holds the group until it is ready.
// Groups live in memory only and end when everyone has left.
package together

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"
	"sync"
	"time"

	"muncher/internal/events"
)

// Errors the API turns into answers.
var (
	ErrNoGroup   = errors.New("no such group; it may have ended")
	ErrNoMember  = errors.New("you are not in this group")
	ErrBadAction = errors.New("unknown action")
	ErrFull      = errors.New("the group is full")
)

const (
	// MemberTimeout drops members whose page stopped sending heartbeats.
	MemberTimeout = 45 * time.Second
	// MaxAge ends groups however busy.
	MaxAge           = 12 * time.Hour
	maxMembers       = 20
	maxGroups        = 500
	maxGroupsPerUser = 3
)

// Member is one player in a group (a person may join from several devices).
type Member struct {
	ID        string
	UserID    string
	Name      string
	Buffering bool
	lastSeen  time.Time
}

// Group is a watch-together session for one title.
type Group struct {
	ID         string
	ItemID     string
	OwnerID    string
	Playing    bool
	PositionMs int64     // where play was at At
	At         time.Time // when PositionMs was true
	members    map[string]*Member
	resume     bool // paused only because someone is loading
	created    time.Time
}

// State is a group as members see it.
type State struct {
	ID         string        `json:"id"`
	ItemID     string        `json:"itemId"`
	Playing    bool          `json:"playing"`
	PositionMs int64         `json:"positionMs"`
	At         int64         `json:"at"`         // Unix ms
	ServerTime int64         `json:"serverTime"` // Unix ms, to work out the clock difference
	Waiting    bool          `json:"waiting"`    // held for someone loading
	Members    []MemberState `json:"members"`
}

// MemberState is a member as others see them.
type MemberState struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Buffering bool   `json:"buffering"`
}

// Service keeps the groups.
type Service struct {
	Bus *events.Bus
	Now func() time.Time

	mu     sync.Mutex
	groups map[string]*Group
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func randomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// position is where play is at t.
func (g *Group) position(t time.Time) int64 {
	if !g.Playing {
		return g.PositionMs
	}
	return g.PositionMs + t.Sub(g.At).Milliseconds()
}

func (s *Service) state(g *Group) State {
	now := s.now()
	st := State{ID: g.ID, ItemID: g.ItemID, Playing: g.Playing, PositionMs: g.PositionMs, At: g.At.UnixMilli(),
		ServerTime: now.UnixMilli(), Waiting: g.resume, Members: []MemberState{}}
	for _, m := range g.members {
		st.Members = append(st.Members, MemberState{m.ID, m.Name, m.Buffering})
	}
	sort.Slice(st.Members, func(i, j int) bool { return st.Members[i].Name < st.Members[j].Name })
	return st
}

// broadcast sends the state to every member's open pages. Called with s.mu held.
func (s *Service) broadcast(g *Group) {
	if s.Bus == nil {
		return
	}
	st := s.state(g)
	sent := map[string]bool{}
	for _, m := range g.members {
		if !sent[m.UserID] {
			sent[m.UserID] = true
			s.Bus.Publish(events.Event{Type: "together", Data: st, UserID: m.UserID})
		}
	}
}

func (s *Service) addMember(g *Group, userID, name string) (*Member, error) {
	if len(g.members) >= maxMembers {
		return nil, ErrFull
	}
	m := &Member{ID: randomID(), UserID: userID, Name: name, lastSeen: s.now()}
	g.members[m.ID] = m
	return m, nil
}

// Create starts a group for an item, paused at startMs, with its creator in it.
func (s *Service) Create(userID, name, itemID string, startMs int64) (State, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep()
	if s.groups == nil {
		s.groups = map[string]*Group{}
	}
	if len(s.groups) >= maxGroups {
		return State{}, "", ErrFull
	}
	// One account cannot take the whole table.
	owned := 0
	for _, g := range s.groups {
		if g.OwnerID == userID {
			owned++
		}
	}
	if owned >= maxGroupsPerUser {
		return State{}, "", ErrFull
	}
	now := s.now()
	g := &Group{ID: randomID(), ItemID: itemID, OwnerID: userID, PositionMs: max(0, startMs), At: now,
		members: map[string]*Member{}, created: now}
	m, _ := s.addMember(g, userID, name)
	s.groups[g.ID] = g
	return s.state(g), m.ID, nil
}

// Get returns a group's state.
func (s *Service) Get(id string) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep()
	g := s.groups[id]
	if g == nil {
		return State{}, ErrNoGroup
	}
	return s.state(g), nil
}

// ItemOf returns the title a group watches (for access checks).
func (s *Service) ItemOf(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.groups[id]; g != nil {
		return g.ItemID, nil
	}
	return "", ErrNoGroup
}

// Join adds a member.
func (s *Service) Join(id, userID, name string) (State, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep()
	g := s.groups[id]
	if g == nil {
		return State{}, "", ErrNoGroup
	}
	m, err := s.addMember(g, userID, name)
	if err != nil {
		return State{}, "", err
	}
	s.broadcast(g)
	return s.state(g), m.ID, nil
}

// Leave removes a member; the last one out ends the group.
func (s *Service) Leave(id, userID, memberID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.groups[id]
	if g == nil {
		return ErrNoGroup
	}
	m := g.members[memberID]
	if m == nil || m.UserID != userID {
		return ErrNoMember
	}
	delete(g.members, memberID)
	s.afterChange(g)
	return nil
}

// Actions members send.
const (
	ActionPlay      = "play"
	ActionPause     = "pause"
	ActionSeek      = "seek"
	ActionBuffering = "buffering"
	ActionReady     = "ready"
	ActionHeartbeat = "heartbeat"
)

// Command applies a member's action. positionMs is where their player is.
func (s *Service) Command(id, userID, memberID, action string, positionMs int64) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.groups[id]
	if g == nil {
		return State{}, ErrNoGroup
	}
	m := g.members[memberID]
	if m == nil || m.UserID != userID {
		return State{}, ErrNoMember
	}
	now := s.now()
	m.lastSeen = now
	positionMs = max(0, positionMs)
	switch action {
	case ActionPlay:
		g.Playing, g.PositionMs, g.At, g.resume = true, positionMs, now, false
		if s.anyBuffering(g) {
			g.Playing, g.resume = false, true
		}
	case ActionPause:
		g.Playing, g.PositionMs, g.At, g.resume = false, positionMs, now, false
	case ActionSeek:
		g.PositionMs, g.At = positionMs, now
	case ActionBuffering:
		m.Buffering = true
		if g.Playing {
			g.PositionMs, g.At, g.Playing, g.resume = g.position(now), now, false, true
		}
	case ActionReady:
		m.Buffering = false
		if g.resume && !s.anyBuffering(g) {
			g.Playing, g.At, g.resume = true, now, false
		}
	case ActionHeartbeat:
		return s.state(g), nil // nothing changed for the others
	default:
		return State{}, ErrBadAction
	}
	s.broadcast(g)
	return s.state(g), nil
}

func (s *Service) anyBuffering(g *Group) bool {
	for _, m := range g.members {
		if m.Buffering {
			return true
		}
	}
	return false
}

// afterChange ends empty groups, lets a group held for a departed loader
// carry on, and tells the others. Called with s.mu held.
func (s *Service) afterChange(g *Group) {
	if len(g.members) == 0 {
		delete(s.groups, g.ID)
		return
	}
	if g.resume && !s.anyBuffering(g) {
		g.Playing, g.At, g.resume = true, s.now(), false
	}
	s.broadcast(g)
}

// sweep drops silent members and old groups. Called with s.mu held.
func (s *Service) sweep() {
	now := s.now()
	for _, g := range s.groups {
		if now.Sub(g.created) > MaxAge {
			delete(s.groups, g.ID)
			continue
		}
		changed := false
		for id, m := range g.members {
			if now.Sub(m.lastSeen) > MemberTimeout {
				delete(g.members, id)
				changed = true
			}
		}
		if changed {
			s.afterChange(g)
		}
	}
}

// Sweep is called periodically to drop silent members.
func (s *Service) Sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep()
}
