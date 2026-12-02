package manager

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/metadata"
)

// fakeImages serves artwork from files the test writes.
type fakeImages struct{ dir string }

func (f fakeImages) File(_ context.Context, img *domain.Image) (string, error) {
	p := filepath.Join(f.dir, img.ID+".jpg")
	return p, os.WriteFile(p, []byte("JPEG "+img.Kind), 0o600)
}

func TestExportNFOAndArtwork(t *testing.T) {
	root, movies, tv := messy(t)
	l := scanned(t, movies, tv)
	l.retitle(t, "movies", "heat", "Heat", 1995)
	// Give Heat the metadata a provider would.
	cards, _ := l.store.Items().TopCards(bg, l.user.ID, l.libs["movies"].ID, db.SortTitle, "", 100, 0)
	var heat *domain.Item
	for _, c := range cards {
		if c.Title == "Heat" {
			heat, _ = l.store.Items().Get(bg, c.ID)
		}
	}
	md := l.store.Metadata()
	heat.Overview, heat.Tagline, heat.ContentRating = "A group of professional bank robbers…", "A Los Angeles crime saga", "R"
	must(t, md.UpdateItem(bg, heat))
	must(t, md.SetExternalIDs(bg, heat.ID, map[string]string{"tmdb": "949", "imdb": "tt0113277"}))
	must(t, md.SetItemTags(bg, heat.ID, "genre", []string{"Crime", "Drama"}))
	al, err := md.UpsertPerson(bg, &domain.Person{Name: "Al Pacino", TmdbID: "1158"})
	must(t, err)
	mann, err := md.UpsertPerson(bg, &domain.Person{Name: "Michael Mann", TmdbID: "638"})
	must(t, err)
	must(t, md.SetItemCredits(bg, heat.ID, []domain.Credit{{PersonID: al.ID, Role: "actor", Character: "Vincent Hanna"},
		{PersonID: mann.ID, Role: "director"}}))
	must(t, md.ReplaceItemImages(bg, heat.ID, "tmdb", []*domain.Image{
		{Kind: domain.ImagePoster, Source: "remote", URL: "https://image.tmdb.org/p.jpg", Selected: true},
		{Kind: domain.ImageBackdrop, Source: "remote", URL: "https://image.tmdb.org/b.jpg", Selected: true},
	}))
	// Heat's old NFO is next to it already.
	oldNFO := filepath.Join(movies, "heat.1995.nfo")

	stage := t.TempDir()
	imgs := fakeImages{dir: t.TempDir()}
	j := &Journal{Store: l.store}
	export := func(opts ExportOptions) *Plan {
		t.Helper()
		plan, err := PlanExport(bg, l.store, imgs, l.libs["movies"].ID, l.user.ID, stage, opts)
		must(t, err)
		must(t, plan.Save(bg, l.store))
		must(t, j.Apply(bg, plan.Batch.ID))
		return plan
	}

	// Without overwriting, the existing NFO stays; artwork is added.
	export(ExportOptions{NFO: true, Artwork: true})
	if b, _ := os.ReadFile(oldNFO); string(b) != "<movie/>" {
		t.Fatalf("existing NFO overwritten: %s", b)
	}
	for _, p := range []string{"heat.1995-poster.jpg", "heat.1995-fanart.jpg"} {
		if _, err := os.Stat(filepath.Join(movies, p)); err != nil {
			t.Fatalf("missing %s", p)
		}
	}
	// Alien has a folder of its own and a poster.jpg of its own: it keeps it.
	if b, _ := os.ReadFile(filepath.Join(movies, "Alien.1979.1080p.BluRay.x264-GRP", "poster.jpg")); string(b) != "poster" {
		t.Fatal("a local poster was replaced")
	}
	if _, err := os.Stat(filepath.Join(movies, "Alien.1979.1080p.BluRay.x264-GRP", "Alien.1979.1080p.BluRay.x264-GRP.nfo")); err != nil {
		t.Fatal("NFO for Alien not written")
	}

	// With overwriting, Heat's NFO is replaced and reads back the same.
	before := tree(t, root)
	plan := export(ExportOptions{NFO: true, Overwrite: true})
	nfo, err := metadata.ReadNFO(oldNFO)
	must(t, err)
	m := nfo.Meta
	if nfo.Kind != "movie" || m.Title != "Heat" || m.Year != 1995 || m.Overview != heat.Overview || m.ContentRating != "R" ||
		m.IDs["tmdb"] != "949" || m.IDs["imdb"] != "tt0113277" || strings.Join(m.Genres, ",") != "Crime,Drama" {
		t.Fatalf("written NFO reads back as %+v", m)
	}
	var actor, director bool
	for _, c := range m.Credits {
		actor = actor || (c.Name == "Al Pacino" && c.Character == "Vincent Hanna")
		director = director || (c.Name == "Michael Mann" && c.Role == "director")
	}
	if !actor || !director {
		t.Fatalf("credits: %+v", m.Credits)
	}
	// An export with nothing new to write plans nothing.
	again, err := PlanExport(bg, l.store, imgs, l.libs["movies"].ID, l.user.ID, stage, ExportOptions{NFO: true, Artwork: true, Overwrite: true})
	must(t, err)
	if len(again.Ops) != 0 {
		t.Fatalf("repeat export: %d steps", len(again.Ops))
	}
	// Undo brings the old NFO back.
	must(t, j.Undo(bg, plan.Batch.ID))
	if d := diff(before, tree(t, root)); d != "" {
		t.Fatalf("undo:\n%s", d)
	}
	if b, _ := os.ReadFile(oldNFO); string(b) != "<movie/>" {
		t.Fatalf("old NFO not restored: %s", b)
	}
}
