package recommend

import (
	"fmt"
	"testing"
	"time"

	"muncher/internal/domain"
)

// bigLib is a library of n titles with a busy household watching it.
func bigLib(n int) (*lib, []domain.WatchRow) {
	l := &lib{kind: map[string]string{}, title: map[string]string{}, seed: 11}
	specs := []spec{animeSpec, actionSpec, romanceSpec, scifiSpec, docSpec, familySpec}
	for k := 0; k < n; k++ {
		sp := specs[k%len(specs)]
		// Many distinct keywords and people, as a real catalogue has.
		sp.keywords = append(append([]string{}, sp.keywords...), fmt.Sprintf("kw%d", l.rnd(n/3)), fmt.Sprintf("kw%d", l.rnd(n/3)))
		sp.actors = append(append([]string{}, sp.actors...), fmt.Sprintf("actor%d", l.rnd(n/4)), fmt.Sprintf("actor%d", l.rnd(n/4)))
		sp.people = append(append([]string{}, sp.people...), fmt.Sprintf("director%d", l.rnd(n/10)))
		l.add(fmt.Sprintf("t%d", k), fmt.Sprintf("Title %d", k), sp, 1950+l.rnd(76), 5+float64(l.rnd(50))/10,
			now.Add(-time.Duration(l.rnd(2000))*day))
	}
	var rows []domain.WatchRow
	for u := 0; u < 8; u++ {
		user := fmt.Sprintf("u%d", u)
		for k := 0; k < 400; k++ {
			id := fmt.Sprintf("t%d", l.rnd(n))
			rows = append(rows, played(user, id, now.Add(-time.Duration(l.rnd(700))*day), 1+l.rnd(2)))
		}
	}
	return l, rows
}

func TestScale(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	l, rows := bigLib(30_000)
	start := time.Now()
	ix := buildIndex(&l.cat, now, 1)
	soc := buildSocial(ix, rows, now)
	built := time.Since(start)
	start = time.Now()
	var mine []domain.WatchRow
	for _, r := range rows {
		if r.UserID == "u0" {
			mine = append(mine, r)
		}
	}
	r := &ranker{ix: ix, soc: soc, prof: buildProfile(ix, engagements(ix, mine, now), nil), user: "u0", now: now}
	rows0 := r.home()
	home := time.Since(start)
	start = time.Now()
	sim := r.similar(5)
	similar := time.Since(start)
	t.Logf("30k titles, %d features: index %v, home %v (%d rows), more like this %v (%d)", len(ix.feats), built, home, len(rows0), similar, len(sim))
	if home > 2*time.Second || similar > time.Second {
		t.Errorf("too slow: home %v, more like this %v", home, similar)
	}
}

func BenchmarkHome(b *testing.B) {
	l, rows := bigLib(30_000)
	ix := buildIndex(&l.cat, now, 1)
	soc := buildSocial(ix, rows, now)
	var mine []domain.WatchRow
	for _, r := range rows {
		if r.UserID == "u0" {
			mine = append(mine, r)
		}
	}
	b.ResetTimer()
	for b.Loop() {
		r := &ranker{ix: ix, soc: soc, prof: buildProfile(ix, engagements(ix, mine, now), nil), user: "u0", now: now}
		r.home()
	}
}

func BenchmarkIndex(b *testing.B) {
	l, _ := bigLib(30_000)
	b.ResetTimer()
	for b.Loop() {
		buildIndex(&l.cat, now, 1)
	}
}
