package metadata

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
	"muncher/internal/images"
	"muncher/internal/library"
	"muncher/internal/secrets"
)

type rig struct {
	t     *testing.T
	store db.Store
	ref   *Refresher
	lib   *domain.Library
	root  string
	user  *domain.User
	imgs  *images.Cache
}

func newRig(t *testing.T, kind domain.LibraryKind) *rig {
	t.Helper()
	client, _ := fakeTMDb(t) // sets MUNCHER_TMDB_URL / IMAGE_URL
	t.Setenv("MUNCHER_TMDB_KEY", "test-key")
	store, err := sqlite.Open(bg, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Migrate(bg); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "media")
	os.MkdirAll(root, 0o755)
	now := db.Now()
	lib := &domain.Library{ID: db.NewID(), Name: "L", Kind: kind, CreatedAt: now, UpdatedAt: now, Paths: []string{root}}
	if err := store.Libraries().Insert(bg, lib); err != nil {
		t.Fatal(err)
	}
	user := &domain.User{ID: db.NewID(), Username: "u", PasswordHash: "x", Role: domain.RoleOwner, CreatedAt: now}
	if err := store.Users().Create(bg, user); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cache := &images.Cache{Store: store, Dir: filepath.Join(t.TempDir(), "img"), Hosts: func() []string { return []string{client.ImageHost()} }}
	return &rig{t: t, store: store, ref: &Refresher{Store: store, Box: box, Log: log}, lib: lib, root: root, user: user, imgs: cache}
}

func (g *rig) file(rel string) string {
	p := filepath.Join(g.root, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(rel), 0o644); err != nil {
		g.t.Fatal(err)
	}
	return p
}

func (g *rig) scanAndRefresh() {
	g.t.Helper()
	sc := &library.Scanner{Store: g.store, Log: g.ref.Log}
	if _, err := sc.Scan(bg, g.lib.ID, nil); err != nil {
		g.t.Fatal(err)
	}
	if err := g.ref.RefreshLibrary(bg, LibraryPayload{LibraryID: g.lib.ID, All: true}, nil); err != nil {
		g.t.Fatal(err)
	}
}

func (g *rig) find(title string) *domain.Item {
	g.t.Helper()
	cards, err := g.store.Items().TopCards(bg, g.user.ID, g.lib.ID, db.SortTitle, "", 100, 0)
	if err != nil {
		g.t.Fatal(err)
	}
	for _, c := range cards {
		if c.Title == title {
			it, err := g.store.Items().Get(bg, c.ID)
			if err != nil {
				g.t.Fatal(err)
			}
			return it
		}
	}
	var got []string
	for _, c := range cards {
		got = append(got, c.Title)
	}
	g.t.Fatalf("no %q in %v", title, got)
	return nil
}

func (g *rig) selected(itemID, kind string) *domain.Image {
	imgs, err := g.store.Metadata().ItemImages(bg, itemID)
	if err != nil {
		g.t.Fatal(err)
	}
	var found *domain.Image
	for _, m := range imgs {
		if m.Kind == kind && m.Selected {
			if found != nil {
				g.t.Fatalf("two selected %s images", kind)
			}
			found = m
		}
	}
	return found
}

func TestRefreshMovies(t *testing.T) {
	g := newRig(t, domain.LibraryMovies)
	g.file("Alien (1979)/Alien (1979).mkv")
	g.file("Alien (1979)/poster.jpg") // local art beats the provider's
	g.file("Heat.1995.1080p.mkv")
	g.file("Halloween.mkv") // ambiguous: stays unmatched
	g.file("Matrix (1999)/Matrix (1999).mkv")
	os.WriteFile(filepath.Join(g.root, "Matrix (1999)", "Matrix (1999).nfo"),
		[]byte(`<movie><title>The Matrix</title><plot>Plot from the NFO.</plot><uniqueid type="tmdb">603</uniqueid></movie>`), 0o644)
	g.scanAndRefresh()

	alien := g.find("Alien")
	ids, _ := g.store.Metadata().ExternalIDs(bg, alien.ID)
	if alien.MatchState != domain.MatchMatched || ids["tmdb"] != "348" || ids["imdb"] != "tt0078748" ||
		alien.Overview == "" || alien.ContentRating != "R" || alien.CommunityRating == nil || alien.MetadataRefreshedAt == nil {
		t.Fatalf("alien: %+v %v", alien, ids)
	}
	tags, _ := g.store.Metadata().ItemTags(bg, alien.ID)
	credits, _ := g.store.Metadata().ItemCredits(bg, alien.ID)
	colls, _ := g.store.Metadata().ItemCollections(bg, alien.ID)
	if len(tags) < 3 || len(credits) != 3 || credits[0].Role != "director" || credits[1].ImageID == "" ||
		len(colls) != 1 || colls[0].Title != "Alien Collection" {
		t.Fatalf("alien extras: tags %+v credits %+v collections %+v", tags, credits, colls)
	}
	if p := g.selected(alien.ID, "poster"); p == nil || p.Source != "local" {
		t.Fatalf("local poster should win: %+v", p)
	}
	if b := g.selected(alien.ID, "backdrop"); b == nil || b.Source != "remote" {
		t.Fatalf("remote backdrop: %+v", b)
	}

	matrix := g.find("The Matrix")
	if matrix.Overview != "Plot from the NFO." || matrix.MatchState != domain.MatchMatched {
		t.Fatalf("NFO should win over TMDb: %q", matrix.Overview)
	}
	halloween := g.find("Halloween")
	if halloween.MatchState != domain.MatchUnmatched {
		t.Fatalf("ambiguous title was matched: %+v", halloween)
	}
	if g.find("Heat").Year == nil {
		t.Fatal("heat")
	}

	// Search uses the provider titles now.
	hits, _ := g.store.Metadata().Search(bg, g.user.ID, "matr", 10)
	if len(hits) != 1 {
		t.Fatalf("search: %+v", hits)
	}
	people, _ := g.store.Metadata().SearchPeople(bg, g.user.ID, "weaver", 5)
	if len(people) != 1 {
		t.Fatalf("people search: %+v", people)
	}

	// Locked fields survive refreshes; unlocking hands them back.
	title := "Vetřelec"
	if _, err := g.ref.EditItem(bg, alien.ID, Edit{Title: &title, Genres: &[]string{"Horor"}}); err != nil {
		t.Fatal(err)
	}
	must(t, g.ref.RefreshItem(bg, alien.ID, Options{}))
	alien, _ = g.store.Items().Get(bg, alien.ID)
	tags, _ = g.store.Metadata().ItemTags(bg, alien.ID)
	genres := 0
	for _, tg := range tags {
		if tg.Kind == "genre" {
			genres++
		}
	}
	if alien.Title != "Vetřelec" || genres != 1 {
		t.Fatalf("locked title/genres overwritten: %q %+v", alien.Title, tags)
	}
	if hits, _ := g.store.Metadata().Search(bg, g.user.ID, "vetrel", 10); len(hits) != 1 {
		t.Fatal("edited title not searchable")
	}
	if _, err := g.ref.EditItem(bg, alien.ID, Edit{Unlock: []string{domain.FieldTitle}}); err != nil {
		t.Fatal(err)
	}
	must(t, g.ref.RefreshItem(bg, alien.ID, Options{}))
	if alien, _ = g.store.Items().Get(bg, alien.ID); alien.Title != "Alien" {
		t.Fatalf("unlocked title not restored: %q", alien.Title)
	}
	empty := " "
	if _, err := g.ref.EditItem(bg, alien.ID, Edit{Title: &empty}); err == nil {
		t.Fatal("empty title accepted")
	}

	// A user's poster choice survives a refresh.
	imgs, _ := g.store.Metadata().ItemImages(bg, alien.ID)
	var remotePoster *domain.Image
	for _, m := range imgs {
		if m.Kind == "poster" && m.Source == "remote" {
			remotePoster = m
		}
	}
	must(t, g.store.Metadata().SelectImage(bg, alien.ID, "poster", remotePoster.ID))
	must(t, g.ref.RefreshItem(bg, alien.ID, Options{}))
	if p := g.selected(alien.ID, "poster"); p == nil || p.URL != remotePoster.URL {
		t.Fatalf("chosen poster lost: %+v", p)
	}

	// Manual match, kept on refresh; then unmatch back to the file name.
	must(t, g.ref.RefreshItem(bg, halloween.ID, Options{MatchTMDb: "948"}))
	must(t, g.ref.RefreshItem(bg, halloween.ID, Options{}))
	halloween, _ = g.store.Items().Get(bg, halloween.ID)
	ids, _ = g.store.Metadata().ExternalIDs(bg, halloween.ID)
	if halloween.MatchState != domain.MatchManual || ids["tmdb"] != "948" || halloween.Year == nil || *halloween.Year != 1978 {
		t.Fatalf("manual match: %+v %v", halloween, ids)
	}
	must(t, g.ref.RefreshItem(bg, halloween.ID, Options{Unmatch: true}))
	halloween, _ = g.store.Items().Get(bg, halloween.ID)
	ids, _ = g.store.Metadata().ExternalIDs(bg, halloween.ID)
	credits, _ = g.store.Metadata().ItemCredits(bg, halloween.ID)
	if halloween.MatchState != domain.MatchUnmatched || len(ids) != 0 || halloween.Year != nil || halloween.Overview != "" || len(credits) != 0 {
		t.Fatalf("unmatch: %+v %v", halloween, ids)
	}
	if p := g.selected(halloween.ID, "poster"); p != nil {
		t.Fatal("provider poster left after unmatch")
	}

	// Candidates for manual matching.
	cands, err := g.ref.SearchCandidates(bg, halloween, "Halloween", 0)
	if err != nil || len(cands) != 3 {
		t.Fatalf("candidates: %v %+v", err, cands)
	}
}

func TestMergeDuplicatesKeepsWatchState(t *testing.T) {
	g := newRig(t, domain.LibraryMovies)
	g.file("Alien (1979)/Alien (1979).mkv")
	sc := &library.Scanner{Store: g.store, Log: g.ref.Log}
	if _, err := sc.Scan(bg, g.lib.ID, nil); err != nil {
		t.Fatal(err)
	}
	// A second copy whose name has no year: a separate item until matched
	// (its NFO names the film).
	g.file("Directors Cut/Alien.mkv")
	os.WriteFile(filepath.Join(g.root, "Directors Cut", "Alien.nfo"),
		[]byte(`<movie><title>Alien</title><uniqueid type="tmdb">348</uniqueid></movie>`), 0o644)
	if _, err := sc.Scan(bg, g.lib.ID, nil); err != nil {
		t.Fatal(err)
	}
	cards, _ := g.store.Items().TopCards(bg, g.user.ID, g.lib.ID, db.SortTitle, "", 10, 0)
	if len(cards) != 2 {
		t.Fatalf("before matching: %d items", len(cards))
	}
	var first, second string
	for _, c := range cards {
		if c.Year == nil {
			second = c.ID
		} else {
			first = c.ID
		}
	}
	if _, err := library.ReportProgress(bg, g.store, g.user.ID, second, 600_000, 7_000_000); err != nil {
		t.Fatal(err)
	}
	// The newer copy is matched first; refreshing the older one must still
	// fold the newer into it.
	must(t, g.ref.RefreshItem(bg, second, Options{}))
	must(t, g.ref.RefreshItem(bg, first, Options{}))
	cards, _ = g.store.Items().TopCards(bg, g.user.ID, g.lib.ID, db.SortTitle, "", 10, 0)
	if len(cards) != 1 {
		t.Fatalf("after matching: %d items", len(cards))
	}
	versions, _ := g.store.Media().ListVersions(bg, cards[0].ID)
	if len(versions) != 2 || cards[0].PositionMs != 600_000 || cards[0].ID != first {
		t.Fatalf("merged item: %d versions, position %d", len(versions), cards[0].PositionMs)
	}
}

func TestRefreshShow(t *testing.T) {
	g := newRig(t, domain.LibraryShows)
	g.file("Lost (2004)/Season 01/Lost - S01E01.mkv")
	g.file("Lost (2004)/Season 01/Lost - S01E02E03.mkv")
	g.file("Lost (2004)/Specials/Lost - S00E01.mkv")
	g.file("Lost (2004)/season01-poster.jpg")
	g.file("Lost (2004)/Season 01/Lost - S01E01-thumb.jpg")
	g.scanAndRefresh()

	lost := g.find("Lost")
	ids, _ := g.store.Metadata().ExternalIDs(bg, lost.ID)
	if ids["tmdb"] != "4607" || ids["tvdb"] != "73739" || lost.Status != "Ended" || lost.ContentRating != "TV-14" {
		t.Fatalf("show: %+v %v", lost, ids)
	}
	tags, _ := g.store.Metadata().ItemTags(bg, lost.ID)
	network := false
	for _, tg := range tags {
		network = network || (tg.Kind == "network" && tg.Name == "ABC")
	}
	credits, _ := g.store.Metadata().ItemCredits(bg, lost.ID)
	if !network || len(credits) != 3 || credits[0].Role != "creator" {
		t.Fatalf("show extras: %+v %+v", tags, credits)
	}
	seasons, _ := g.store.Items().ChildCards(bg, g.user.ID, lost.ID)
	if len(seasons) != 2 || seasons[1].Title != "Season 1" {
		t.Fatalf("seasons: %+v", seasons)
	}
	if p := g.selected(seasons[1].ID, "poster"); p == nil || p.Source != "local" {
		t.Fatalf("season poster: %+v", p)
	}
	eps, _ := g.store.Items().ChildCards(bg, g.user.ID, seasons[1].ID)
	if len(eps) != 2 || eps[0].Title != "Pilot (1)" || eps[1].Title != "Pilot (2) / Tabula Rasa" {
		t.Fatalf("episodes: %q %q", eps[0].Title, eps[1].Title)
	}
	if s := g.selected(eps[0].ID, "still"); s == nil || s.Source != "local" {
		t.Fatalf("local thumb: %+v", s)
	}
	if s := g.selected(eps[1].ID, "still"); s == nil || s.Source != "remote" {
		t.Fatalf("remote still: %+v", s)
	}
	special, _ := g.store.Items().ChildCards(bg, g.user.ID, seasons[0].ID)
	if len(special) != 1 || special[0].Title != "The Journey" {
		t.Fatalf("specials: %+v", special)
	}
	// Refreshing an episode refreshes its show.
	must(t, g.ref.RefreshItem(bg, eps[0].ID, Options{}))
}

func TestNoKeyUsesFilesOnly(t *testing.T) {
	g := newRig(t, domain.LibraryMovies)
	t.Setenv("MUNCHER_TMDB_KEY", "")
	g.file("Heat (1995)/Heat (1995).mkv")
	os.WriteFile(filepath.Join(g.root, "Heat (1995)", "movie.nfo"),
		[]byte(`<movie><title>Heat</title><plot>From the NFO.</plot><genre>Crime</genre></movie>`), 0o644)
	g.scanAndRefresh()
	heat := g.find("Heat")
	if heat.Overview != "From the NFO." || heat.MetadataRefreshedAt == nil {
		t.Fatalf("nfo only: %+v", heat)
	}
	if _, err := g.ref.SearchCandidates(bg, heat, "", 0); !errors.Is(err, ErrNoTMDbKey) {
		t.Fatalf("candidates without key: %v", err)
	}
}

func TestImageCache(t *testing.T) {
	g := newRig(t, domain.LibraryMovies)
	g.file("Alien (1979)/Alien (1979).mkv")
	g.scanAndRefresh()
	alien := g.find("Alien")
	poster := g.selected(alien.ID, "poster")
	path, err := g.imgs.File(bg, poster)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(path); err != nil || st.Size() == 0 {
		t.Fatalf("downloaded file: %v", err)
	}
	again, _ := g.store.Metadata().GetImage(bg, poster.ID)
	if again.Path != path {
		t.Fatal("cached path not recorded")
	}
	// Disallowed hosts and schemes are refused.
	for _, u := range []string{"http://169.254.169.254/latest/meta-data", "file:///etc/passwd", "https://evil.example/x.jpg"} {
		if _, err := g.imgs.File(context.Background(), &domain.Image{ID: db.NewID(), Source: "remote", URL: u}); !errors.Is(err, images.ErrNotAllowed) {
			t.Errorf("%s: %v", u, err)
		}
	}
	// Local images must be inside the library.
	outside := filepath.Join(t.TempDir(), "x.jpg")
	os.WriteFile(outside, []byte("x"), 0o644)
	link := filepath.Join(g.root, "Alien (1979)", "fanart.jpg")
	os.Symlink(outside, link)
	if _, err := g.imgs.File(bg, &domain.Image{Source: "local", ItemID: alien.ID, Path: link}); !errors.Is(err, images.ErrNotAllowed) {
		t.Fatalf("symlink escaping the library: %v", err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestBulkEditAndEpisodeGuide(t *testing.T) {
	g := newRig(t, domain.LibraryMovies)
	g.file("Alien (1979)/Alien (1979).mkv")
	g.file("Heat (1995)/Heat (1995).mkv")
	g.scanAndRefresh()
	alien, heat := g.find("Alien"), g.find("Heat")
	r := "18"
	n, err := g.ref.BulkEdit(bg, []string{alien.ID, heat.ID}, BulkChange{AddGenres: []string{"Classic"}, RemoveGenres: []string{"horror"}, ContentRating: &r})
	if err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	tags, _ := g.store.Metadata().ItemTags(bg, alien.ID)
	var genres []string
	for _, tg := range tags {
		if tg.Kind == "genre" {
			genres = append(genres, tg.Name)
		}
	}
	if strings.Join(genres, ",") != "Classic,Science Fiction" {
		t.Fatalf("alien genres: %v", genres)
	}
	alien, _ = g.store.Items().Get(bg, alien.ID)
	if alien.ContentRating != "18" || !strings.Contains(alien.LockedFields, "contentRating") || alien.ContentAge == nil || *alien.ContentAge != 18 {
		t.Fatalf("alien after bulk edit: %+v", alien)
	}
	// A refresh keeps the bulk edit.
	must(t, g.ref.RefreshItem(bg, alien.ID, Options{}))
	if alien, _ = g.store.Items().Get(bg, alien.ID); alien.ContentRating != "18" {
		t.Fatal("refresh undid the bulk edit")
	}

	aired, err := g.ref.Aired(bg, "4607", time.Date(2004, 9, 25, 0, 0, 0, 0, time.UTC))
	if err != nil || len(aired[1]) != 1 || aired[1][0] != 1 {
		t.Fatalf("aired by 25 September 2004: %v %v", aired, err)
	}
}
