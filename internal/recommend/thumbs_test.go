package recommend

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"muncher/internal/domain"
)

// Thumbs are an explicit signal: up weighs more than a favourite, down
// counts like "Not interested".
func TestThumbsEngagement(t *testing.T) {
	at := now.Add(-day)
	base := played("u", "m", at, 1)
	fav := base
	fav.Favorite = true
	plain := movieEngagement(base, at, now).w
	favW := movieEngagement(fav, at, now).w

	if favW <= plain {
		t.Fatalf("favourite %.2f vs watched %.2f", favW, plain)
	}
	ix := newLib().index()
	id := ix.items[0].id
	rows := []domain.WatchRow{played("u", id, at, 1)}
	pos := ix.pos[id]
	withUp := engagementsWith(ix, rows, thumbs{pos: {v: 1, at: at}}, now)[pos]
	withDown := engagementsWith(ix, rows, thumbs{pos: {v: -1, at: at}}, now)[pos]
	if withUp.w <= favW {
		t.Errorf("thumb up %.2f should weigh more than a favourite %.2f", withUp.w, favW)
	}
	if withDown.w >= 0 || !withDown.touched {
		t.Errorf("thumb down %.2f should be negative and keep the title out", withDown.w)
	}
	// A thumb alone, with no play, counts and keeps the title from coming back.
	alone := engagementsWith(ix, nil, thumbs{pos: {v: 1, at: at}}, now)[pos]
	if alone.w <= 0 || !alone.touched {
		t.Errorf("thumb up on an unplayed title: %+v", alone)
	}
}

// A person's thumbs steer their own home: a thumb up on a comedy lifts
// comedies, thumbs down on crime films push crime away and drop the
// disliked titles, and nobody else's home changes.
func TestThumbsSteerRecommendations(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	for k := 0; k < 6; k++ {
		f.movie(fmt.Sprintf("crime%d", k), "Crime", "Thriller")
		f.movie(fmt.Sprintf("comedy%d", k), "Comedy", "Family")
	}
	me, twin := f.user("me", true), f.user("twin", true)
	for _, u := range []*domain.User{me, twin} {
		f.watch(u, "crime0")
		f.watch(u, "crime1")
	}
	e := New(f.s, nil)
	kind := func(id string) string {
		for key, it := range f.items {
			if it.ID == id {
				return key[:5]
			}
		}
		return id
	}
	got := homeIDs(t, e, me)
	if len(got) == 0 || kind(got[0]) != "crime" {
		t.Fatalf("a crime watcher starts with crime: %v", got)
	}

	// Thumbs down on what they watched, up on a comedy.
	must(t, e.SetRating(ctx, me.ID, f.items["crime0"].ID, domain.RatingDown))
	must(t, e.SetRating(ctx, me.ID, f.items["crime1"].ID, domain.RatingDown))
	must(t, e.SetRating(ctx, me.ID, f.items["comedy0"].ID, domain.RatingUp))
	if r, err := e.Rating(ctx, me.ID, f.items["comedy0"].ID); err != nil || r != domain.RatingUp {
		t.Fatalf("rating = %d, %v", r, err)
	}
	got = homeIDs(t, e, me)
	if len(got) == 0 || kind(got[0]) != "comed" {
		t.Errorf("after the thumbs, comedy leads: %v", describeIDs(f, got))
	}
	if slices.Contains(got, f.items["comedy0"].ID) {
		t.Error("a thumbs-up title is recommended back to them")
	}
	crimeAt := func(ids []string) int {
		for i, id := range ids {
			if kind(id) == "crime" {
				return i
			}
		}
		return len(ids)
	}
	if crimeAt(got) == 0 {
		t.Errorf("crime still first: %v", describeIDs(f, got))
	}

	// A thumb down on a title takes it out of their home, at once.
	next := f.items[kind2(f, got[0])]
	must(t, e.SetRating(ctx, me.ID, next.ID, domain.RatingDown))
	if slices.Contains(homeIDs(t, e, me), next.ID) {
		t.Error("a disliked title is still recommended")
	}
	// Taking the thumb back brings it back.
	must(t, e.SetRating(ctx, me.ID, next.ID, 0))
	if !slices.Contains(homeIDs(t, e, me), next.ID) {
		t.Error("not back after taking the thumb back")
	}

	// The other person, who watched the same, is unaffected.
	other := homeIDs(t, e, twin)
	if len(other) == 0 || kind(other[0]) != "crime" {
		t.Errorf("someone else's thumbs changed this home: %v", describeIDs(f, other))
	}
}

func kind2(f *fixture, id string) string {
	for key, it := range f.items {
		if it.ID == id {
			return key
		}
	}
	return ""
}

func describeIDs(f *fixture, ids []string) []string {
	var out []string
	for _, id := range ids {
		out = append(out, kind2(f, id))
	}
	return out
}
