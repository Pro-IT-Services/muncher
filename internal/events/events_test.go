package events

import "testing"

func TestPublishSubscribe(t *testing.T) {
	b := New()
	s := b.Subscribe(2)
	b.Publish(Event{Type: "a"})
	b.Publish(Event{Type: "b"})
	b.Publish(Event{Type: "c"}) // buffer full: dropped
	if e := <-s.C; e.Type != "a" || e.At.IsZero() {
		t.Fatalf("got %+v", e)
	}
	if e := <-s.C; e.Type != "b" {
		t.Fatalf("got %+v", e)
	}
	if !s.TakeDropped() || s.TakeDropped() {
		t.Fatal("dropped flag should be set once")
	}
	s.Close()
	s.Close() // idempotent
	if _, ok := <-s.C; ok {
		t.Fatal("channel should be closed")
	}
	if b.Subscribers() != 0 {
		t.Fatal("subscriber not removed")
	}
	b.Publish(Event{Type: "after-close"}) // must not panic
}

func TestVisibility(t *testing.T) {
	cases := []struct {
		e     Event
		user  string
		admin bool
		want  bool
	}{
		{Event{}, "u", false, true},
		{Event{AdminOnly: true}, "u", false, false},
		{Event{AdminOnly: true}, "u", true, true},
		{Event{UserID: "u"}, "u", false, true},
		{Event{UserID: "u"}, "other", true, false},
	}
	for i, c := range cases {
		if got := c.e.VisibleTo(c.user, c.admin); got != c.want {
			t.Errorf("case %d: got %v", i, got)
		}
	}
}
