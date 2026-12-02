package storetest

import (
	"errors"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

func bp(b bool) *bool { return &b }

func testRequests(t *testing.T, s db.Store) {
	alice := newUser("alice", domain.RoleUser)
	bob := newUser("bob", domain.RoleUser)
	must(t, s.Users().Create(ctx(), alice))
	must(t, s.Users().Create(ctx(), bob))
	rq := s.Requests()

	// Targets: one default per kind and quality.
	r1 := &domain.FulfilTarget{Kind: domain.TargetRadarr, Name: "Radarr", BaseURL: "http://radarr:7878", SecretEnc: "enc",
		IsDefault: true, Enabled: true, Options: `{"profileId":1}`}
	must(t, rq.InsertTarget(ctx(), r1))
	r2 := &domain.FulfilTarget{Kind: domain.TargetRadarr, Name: "Radarr 2", BaseURL: "http://radarr2:7878", IsDefault: true, Enabled: true}
	must(t, rq.InsertTarget(ctx(), r2))
	r4k := &domain.FulfilTarget{Kind: domain.TargetRadarr, Name: "Radarr 4K", BaseURL: "http://radarr4k:7878", Is4K: true, IsDefault: true}
	must(t, rq.InsertTarget(ctx(), r4k))
	got, err := rq.GetTarget(ctx(), r1.ID)
	must(t, err)
	if got.IsDefault || got.Name != "Radarr" || got.SecretEnc != "enc" || !got.Enabled {
		t.Fatalf("first target after a second default: %+v", got)
	}
	jsonEqual(t, got.Options, `{"profileId":1}`)
	if g, _ := rq.GetTarget(ctx(), r4k.ID); !g.IsDefault || !g.Is4K || g.Enabled {
		t.Fatalf("4K target: %+v", g)
	}
	r1.IsDefault, r1.Name = true, "Main Radarr"
	must(t, rq.UpdateTarget(ctx(), r1))
	if g, _ := rq.GetTarget(ctx(), r2.ID); g.IsDefault {
		t.Fatal("updating a target to default left another default")
	}
	list, err := rq.Targets(ctx())
	must(t, err)
	if len(list) != 3 {
		t.Fatalf("targets %d", len(list))
	}

	// Requests with seasons, filters and counts.
	y := 1979
	movie := &domain.Request{RequestedBy: alice.ID, MediaType: domain.MediaMovie, TmdbID: 348, ImdbID: "tt0078748",
		Title: "Alien", Year: &y, PosterPath: "/alien.jpg", Status: domain.RequestPending, Note: "please"}
	must(t, s.InTx(ctx(), func(r db.Repos) error { return r.Requests().Insert(ctx(), movie) }))
	tvdb := 81189
	show := &domain.Request{RequestedBy: bob.ID, MediaType: domain.MediaShow, TmdbID: 1396, TvdbID: &tvdb, Title: "Breaking Bad",
		Status: domain.RequestApproved, Seasons: []domain.RequestSeason{{Number: 2, Status: domain.RequestApproved},
			{Number: 1, Status: domain.RequestApproved}}}
	must(t, s.InTx(ctx(), func(r db.Repos) error { return r.Requests().Insert(ctx(), show) }))
	declined := &domain.Request{RequestedBy: alice.ID, MediaType: domain.MediaMovie, TmdbID: 679, Title: "Aliens",
		Status: domain.RequestDeclined}
	must(t, rq.Insert(ctx(), declined))

	g, err := rq.Get(ctx(), show.ID)
	must(t, err)
	if g.RequesterName != "bob" || len(g.Seasons) != 2 || g.Seasons[0].Number != 1 || g.TvdbID == nil || *g.TvdbID != tvdb ||
		g.TargetOptions != "{}" {
		t.Fatalf("show request: %+v", g)
	}
	g, _ = rq.Get(ctx(), movie.ID)
	if g.Year == nil || *g.Year != 1979 || g.ImdbID != "tt0078748" || g.Note != "please" || g.Is4K || len(g.Seasons) != 0 {
		t.Fatalf("movie request: %+v", g)
	}
	count := func(f domain.RequestFilter, want int) {
		t.Helper()
		l, err := rq.List(ctx(), f)
		must(t, err)
		n, err := rq.Count(ctx(), f)
		must(t, err)
		if len(l) != want || n != int64(want) {
			t.Fatalf("filter %+v: %d listed, %d counted, want %d", f, len(l), n, want)
		}
	}
	count(domain.RequestFilter{}, 3)
	count(domain.RequestFilter{UserID: alice.ID}, 2)
	count(domain.RequestFilter{Status: "open"}, 2)
	count(domain.RequestFilter{Status: domain.RequestDeclined}, 1)
	count(domain.RequestFilter{MediaType: domain.MediaShow}, 1)
	count(domain.RequestFilter{MediaType: domain.MediaMovie, TmdbID: 348}, 1)
	count(domain.RequestFilter{UserID: "not-a-user"}, 0)
	l, _ := rq.List(ctx(), domain.RequestFilter{Limit: 1, Offset: 1})
	if len(l) != 1 || l[0].ID != show.ID { // newest first
		t.Fatalf("paging: %v", l)
	}

	since := db.Now().Add(-time.Hour)
	if n, _ := rq.CountMoviesSince(ctx(), alice.ID, since); n != 1 {
		t.Fatalf("alice's movies %d (declined ones do not count)", n)
	}
	if n, _ := rq.CountSeasonsSince(ctx(), bob.ID, since); n != 2 {
		t.Fatalf("bob's seasons %d", n)
	}
	if n, _ := rq.CountMoviesSince(ctx(), alice.ID, db.Now().Add(time.Hour)); n != 0 {
		t.Fatalf("future window %d", n)
	}

	// Deciding, statuses and seasons.
	now := db.Now()
	movie.Status, movie.DecidedBy, movie.DecidedAt, movie.TargetID, movie.TargetOptions, movie.Is4K =
		domain.RequestApproved, bob.ID, &now, r1.ID, `{"rootFolder":"/movies"}`, true
	must(t, rq.Decide(ctx(), movie))
	g, _ = rq.Get(ctx(), movie.ID)
	if g.Status != domain.RequestApproved || g.DecidedBy != bob.ID || g.DecidedAt == nil || g.TargetID != r1.ID || !g.Is4K {
		t.Fatalf("decided: %+v", g)
	}
	jsonEqual(t, g.TargetOptions, `{"rootFolder":"/movies"}`)
	must(t, rq.SetSeasonStatus(ctx(), show.ID, 2, domain.RequestAvailable))
	must(t, rq.SetExternalIDs(ctx(), show.ID, nil, "tt0903747"))
	g, _ = rq.Get(ctx(), show.ID)
	if g.Seasons[1].Status != domain.RequestAvailable || g.Seasons[0].Status != domain.RequestApproved || g.TvdbID != nil ||
		g.ImdbID != "tt0903747" {
		t.Fatalf("seasons and ids: %+v", g)
	}

	// Catalogue matches, with the tallest version.
	lib := newLibrary(t, s, domain.LibraryMovies, "/m")
	it := newItem(lib, domain.ItemMovie, "alien", "Alien", "", "")
	must(t, s.Items().Insert(ctx(), it))
	must(t, s.Metadata().SetExternalIDs(ctx(), it.ID, map[string]string{"tmdb": "348"}))
	v, _ := addFile(t, s, lib, it, "/m/alien.mkv", "h1")
	h := 2160
	v.Height = &h
	must(t, s.Media().UpdateVersionMedia(ctx(), v))
	must(t, s.Items().RefreshAvailability(ctx(), lib.ID))
	m, err := rq.FindInLibrary(ctx(), domain.ItemMovie, "tmdb", "348")
	must(t, err)
	if len(m) != 1 || m[0].ItemID != it.ID || m[0].LibraryID != lib.ID || !m[0].Available || m[0].MaxHeight != 2160 {
		t.Fatalf("library match: %+v", m)
	}
	if m, _ := rq.FindInLibrary(ctx(), domain.ItemShow, "tmdb", "348"); len(m) != 0 {
		t.Fatalf("kind ignored: %+v", m)
	}
	must(t, rq.SetStatus(ctx(), movie.ID, domain.RequestAvailable, it.ID, &now))
	g, _ = rq.Get(ctx(), movie.ID)
	if g.Status != domain.RequestAvailable || g.ItemID != it.ID || g.AvailableAt == nil {
		t.Fatalf("available: %+v", g)
	}
	wantErr(t, rq.SetStatus(ctx(), db.NewID(), domain.RequestAvailable, "", nil), db.ErrNotFound)

	// Fulfilments.
	f := &domain.Fulfilment{RequestID: movie.ID, TargetID: r1.ID, TargetName: "Main Radarr", ExternalRef: "12", State: domain.FulfilSent}
	must(t, rq.AddFulfilment(ctx(), f))
	f.State, f.Detail, f.LastCheckedAt = domain.FulfilDownloading, "45%", &now
	must(t, rq.UpdateFulfilment(ctx(), f))
	fs, err := rq.Fulfilments(ctx(), movie.ID)
	must(t, err)
	if len(fs) != 1 || fs[0].State != domain.FulfilDownloading || fs[0].Detail != "45%" || fs[0].LastCheckedAt == nil ||
		fs[0].ExternalRef != "12" || fs[0].TargetID != r1.ID {
		t.Fatalf("fulfilments: %+v", fs)
	}
	// Removing a target keeps the history.
	must(t, rq.DeleteTarget(ctx(), r1.ID))
	fs, _ = rq.Fulfilments(ctx(), movie.ID)
	g, _ = rq.Get(ctx(), movie.ID)
	if len(fs) != 1 || fs[0].TargetID != "" || fs[0].TargetName != "Main Radarr" || g.TargetID != "" {
		t.Fatalf("after deleting the target: %+v %+v", fs, g)
	}

	// Rules.
	_, err = rq.Rules(ctx(), alice.ID)
	wantErr(t, err, db.ErrNotFound)
	must(t, rq.SetRules(ctx(), &domain.RequestRules{UserID: alice.ID, AutoApprove: bp(true), MovieQuota: ip(0), ShowDays: ip(7)}))
	rules, err := rq.Rules(ctx(), alice.ID)
	must(t, err)
	if rules.AutoApprove == nil || !*rules.AutoApprove || rules.CanRequest != nil || rules.MovieQuota == nil || *rules.MovieQuota != 0 ||
		rules.ShowDays == nil || *rules.ShowDays != 7 || rules.Can4K != nil {
		t.Fatalf("rules: %+v", rules)
	}
	must(t, rq.SetRules(ctx(), &domain.RequestRules{UserID: alice.ID, CanRequest: bp(false)}))
	if rules, _ = rq.Rules(ctx(), alice.ID); rules.AutoApprove != nil || *rules.CanRequest {
		t.Fatalf("replaced rules: %+v", rules)
	}
	must(t, rq.SetRules(ctx(), &domain.RequestRules{UserID: alice.ID}))
	_, err = rq.Rules(ctx(), alice.ID)
	wantErr(t, err, db.ErrNotFound)

	// A deleted user's requests stay, without a requester.
	must(t, s.Users().Delete(ctx(), bob.ID))
	g, err = rq.Get(ctx(), show.ID)
	must(t, err)
	if g.RequestedBy != "" || g.RequesterName != "" {
		t.Fatalf("after deleting the requester: %+v", g)
	}
	// Deleting the item unlinks the request.
	must(t, s.Items().Delete(ctx(), it.ID))
	if g, _ = rq.Get(ctx(), movie.ID); g.ItemID != "" {
		t.Fatal("request still points at a deleted item")
	}
	must(t, rq.Delete(ctx(), show.ID))
	_, err = rq.Get(ctx(), show.ID)
	wantErr(t, err, db.ErrNotFound)
	wantErr(t, rq.Delete(ctx(), show.ID), db.ErrNotFound)
}

func testIssues(t *testing.T, s db.Store) {
	alice := newUser("alice", domain.RoleUser)
	admin := newUser("admin", domain.RoleAdmin)
	must(t, s.Users().Create(ctx(), alice))
	must(t, s.Users().Create(ctx(), admin))
	lib := newLibrary(t, s, domain.LibraryShows, "/tv")
	show := newItem(lib, domain.ItemShow, "bb", "Breaking Bad", "", "")
	must(t, s.Items().Insert(ctx(), show))
	season := newItem(lib, domain.ItemSeason, "bb/1", "Season 1", show.ID, show.ID)
	must(t, s.Items().Insert(ctx(), season))
	ep := newItem(lib, domain.ItemEpisode, "bb/1/1", "Pilot", season.ID, show.ID)
	must(t, s.Items().Insert(ctx(), ep))
	is := s.Issues()

	i1 := &domain.Issue{ItemID: ep.ID, ReportedBy: alice.ID, Kind: "audio", Body: "No sound after 10 minutes"}
	must(t, is.Insert(ctx(), i1))
	i2 := &domain.Issue{ItemID: show.ID, ReportedBy: admin.ID, Kind: "metadata", Body: "Wrong poster"}
	must(t, is.Insert(ctx(), i2))
	g, err := is.Get(ctx(), i1.ID)
	must(t, err)
	if g.Status != domain.IssueOpen || g.ReporterName != "alice" || g.ItemTitle != "Pilot" || g.ItemKind != domain.ItemEpisode ||
		g.ShowTitle != "Breaking Bad" || g.Comments != 0 {
		t.Fatalf("issue: %+v", g)
	}
	must(t, is.AddComment(ctx(), &domain.IssueComment{IssueID: i1.ID, UserID: admin.ID, Body: "Looking into it"}))
	must(t, is.AddComment(ctx(), &domain.IssueComment{IssueID: i1.ID, UserID: alice.ID, Body: "Thanks"}))
	cs, err := is.Comments(ctx(), i1.ID)
	must(t, err)
	if len(cs) != 2 || cs[0].Body != "Looking into it" || cs[0].UserName != "admin" {
		t.Fatalf("comments: %+v", cs)
	}
	if g, _ = is.Get(ctx(), i1.ID); g.Comments != 2 {
		t.Fatalf("comment count %d", g.Comments)
	}
	at := db.Now()
	must(t, is.SetStatus(ctx(), i2.ID, domain.IssueResolved, admin.ID, &at))
	list := func(f domain.IssueFilter, want int) []*domain.Issue {
		t.Helper()
		l, err := is.List(ctx(), f)
		must(t, err)
		if len(l) != want {
			t.Fatalf("filter %+v: %d, want %d", f, len(l), want)
		}
		return l
	}
	list(domain.IssueFilter{}, 2)
	list(domain.IssueFilter{Status: domain.IssueOpen}, 1)
	if l := list(domain.IssueFilter{Status: domain.IssueResolved}, 1); l[0].ResolvedBy != admin.ID || l[0].ResolvedAt == nil {
		t.Fatalf("resolved: %+v", l[0])
	}
	list(domain.IssueFilter{UserID: alice.ID}, 1)
	list(domain.IssueFilter{ItemID: show.ID}, 2) // the show and its episodes
	list(domain.IssueFilter{ItemID: ep.ID}, 1)
	must(t, is.Touch(ctx(), i1.ID, at.Add(time.Minute)))
	if l := list(domain.IssueFilter{}, 2); l[0].ID != i1.ID {
		t.Fatal("recently active issues come first")
	}
	wantErr(t, is.SetStatus(ctx(), db.NewID(), domain.IssueResolved, "", nil), db.ErrNotFound)

	// Removing the episode removes its issues and their comments.
	must(t, s.Items().Delete(ctx(), ep.ID))
	_, err = is.Get(ctx(), i1.ID)
	wantErr(t, err, db.ErrNotFound)
	must(t, is.Delete(ctx(), i2.ID))
	wantErr(t, is.Delete(ctx(), i2.ID), db.ErrNotFound)

	// Ratings.
	votes := 900000
	must(t, s.Metadata().SetRatings(ctx(), show.ID, []domain.Rating{{Source: domain.RatingIMDb, Value: 9.5, Votes: &votes},
		{Source: domain.RatingRottenTomatoes, Value: 96}}))
	rs, err := s.Metadata().Ratings(ctx(), show.ID)
	must(t, err)
	if len(rs) != 2 || rs[0].Source != domain.RatingIMDb || rs[0].Value != 9.5 || rs[0].Votes == nil || *rs[0].Votes != votes ||
		rs[1].Votes != nil {
		t.Fatalf("ratings: %+v", rs)
	}
	must(t, s.Metadata().SetRatings(ctx(), show.ID, nil))
	if rs, _ = s.Metadata().Ratings(ctx(), show.ID); len(rs) != 0 {
		t.Fatalf("ratings after clearing: %+v", rs)
	}
	if err := s.Issues().Insert(ctx(), &domain.Issue{ItemID: db.NewID(), Kind: "video"}); err == nil || errors.Is(err, db.ErrConflict) {
		t.Fatalf("issue for a missing item: %v", err)
	}
}
