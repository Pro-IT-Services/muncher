package together

import (
	"errors"
	"testing"
	"time"

	"muncher/internal/events"
)

func TestGroup(t *testing.T) {
	clock := time.Unix(1_000_000, 0)
	bus := events.New()
	sub := bus.Subscribe(100)
	defer sub.Close()
	s := &Service{Bus: bus, Now: func() time.Time { return clock }}

	st, ann, err := s.Create("u-ann", "Ann", "item-1", 60_000)
	if err != nil || st.Playing || st.PositionMs != 60_000 || len(st.Members) != 1 {
		t.Fatalf("create: %+v %v", st, err)
	}
	st, bob, err := s.Join(st.ID, "u-bob", "Bob")
	if err != nil || len(st.Members) != 2 {
		t.Fatalf("join: %+v %v", st, err)
	}
	id := st.ID
	if _, err := s.Command(id, "u-bob", ann, ActionPlay, 0); !errors.Is(err, ErrNoMember) {
		t.Fatalf("someone else's member id: %v", err)
	}

	// Play, then time passes: the position moves on.
	st, _ = s.Command(id, "u-ann", ann, ActionPlay, 60_000)
	clock = clock.Add(5 * time.Second)
	if !st.Playing {
		t.Fatal("not playing")
	}
	// Bob loads: the group holds at the right place, then carries on.
	st, _ = s.Command(id, "u-bob", bob, ActionBuffering, 0)
	if st.Playing || !st.Waiting || st.PositionMs != 65_000 {
		t.Fatalf("held: %+v", st)
	}
	clock = clock.Add(2 * time.Second)
	st, _ = s.Command(id, "u-bob", bob, ActionReady, 0)
	if !st.Playing || st.Waiting || st.PositionMs != 65_000 || st.At != clock.UnixMilli() {
		t.Fatalf("resumed: %+v", st)
	}
	// Seek while playing keeps playing; pause stops.
	st, _ = s.Command(id, "u-ann", ann, ActionSeek, 120_000)
	if !st.Playing || st.PositionMs != 120_000 {
		t.Fatalf("seek: %+v", st)
	}
	st, _ = s.Command(id, "u-bob", bob, ActionPause, 121_000)
	if st.Playing || st.PositionMs != 121_000 {
		t.Fatalf("pause: %+v", st)
	}
	if _, err := s.Command(id, "u-ann", ann, "dance", 0); !errors.Is(err, ErrBadAction) {
		t.Fatalf("bad action: %v", err)
	}

	// Every change went to both people.
	seen := map[string]int{}
	for len(sub.C) > 0 {
		e := <-sub.C
		if e.Type == "together" {
			seen[e.UserID]++
		}
	}
	if seen["u-ann"] < 5 || seen["u-bob"] < 5 {
		t.Fatalf("events: %v", seen)
	}

	// A member who goes quiet is dropped; a held group then carries on.
	s.Command(id, "u-ann", ann, ActionPlay, 121_000)
	s.Command(id, "u-bob", bob, ActionBuffering, 0)
	clock = clock.Add(30 * time.Second)
	s.Command(id, "u-ann", ann, ActionHeartbeat, 0)
	clock = clock.Add(20 * time.Second)
	s.Sweep()
	st, _ = s.Get(id)
	if len(st.Members) != 1 || !st.Playing {
		t.Fatalf("after Bob went quiet: %+v", st)
	}
	// The last one out ends the group.
	if err := s.Leave(id, "u-ann", ann); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(id); !errors.Is(err, ErrNoGroup) {
		t.Fatalf("group still there: %v", err)
	}
}
