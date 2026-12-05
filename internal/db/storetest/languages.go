package storetest

import (
	"errors"
	"testing"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// Users' languages, and items' titles and descriptions in other languages.
func testLanguages(t *testing.T, s db.Store) {
	a, b, c := newUser("lang-a", domain.RoleUser), newUser("lang-b", domain.RoleUser), newUser("lang-c", domain.RoleUser)
	for _, u := range []*domain.User{a, b, c} {
		must(t, s.Users().Create(ctx(), u))
	}
	langs, err := s.Users().Languages(ctx())
	must(t, err)
	if len(langs) != 0 {
		t.Fatalf("no one chose a language yet: %v", langs)
	}
	must(t, s.Users().SetLanguage(ctx(), a.ID, "sk"))
	must(t, s.Users().SetLanguage(ctx(), b.ID, "cs"))
	must(t, s.Users().SetLanguage(ctx(), c.ID, "sk"))
	got, err := s.Users().Get(ctx(), a.ID)
	must(t, err)
	if got.Language != "sk" {
		t.Fatalf("language: %q", got.Language)
	}
	// The quality ceilings an admin sets are kept apart from the other fields:
	// a general update does not touch them.
	must(t, s.Users().SetMaxQuality(ctx(), a.ID, "1080p", "480p"))
	a.DisplayName = "Renamed"
	must(t, s.Users().Update(ctx(), a))
	if got, err = s.Users().Get(ctx(), a.ID); err != nil || got.MaxQualityHome != "1080p" || got.MaxQualityAway != "480p" {
		t.Fatalf("ceilings: %+v %v", got, err)
	}
	if err := s.Users().SetMaxQuality(ctx(), "00000000-0000-0000-0000-000000000000", "", ""); err != nil && !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("ceiling of an unknown user: %v", err)
	}
	langs, err = s.Users().Languages(ctx())
	must(t, err)
	if len(langs) != 2 || langs[0] != "cs" || langs[1] != "sk" {
		t.Fatalf("languages in use: %v", langs)
	}
	// A disabled user's language is not fetched any more.
	b.Disabled = true
	must(t, s.Users().Update(ctx(), b))
	if langs, _ = s.Users().Languages(ctx()); len(langs) != 1 || langs[0] != "sk" {
		t.Fatalf("languages without the disabled user: %v", langs)
	}

	lib := newLibrary(t, s, domain.LibraryMovies, "/lang")
	m1 := newItem(lib, domain.ItemMovie, "movie:lang:1", "Spirited Away", "", "")
	m2 := newItem(lib, domain.ItemMovie, "movie:lang:2", "Heat", "", "")
	must(t, s.Items().Insert(ctx(), m1))
	must(t, s.Items().Insert(ctx(), m2))
	must(t, s.InTx(ctx(), func(r db.Repos) error {
		return r.Metadata().SetTranslations(ctx(), m1.ID, []domain.Translation{
			{Language: "sk", Title: "Cesta do fantázie", Overview: "Čihiro…"},
			{Language: "cs", Title: "Cesta do fantazie"},
		})
	}))
	tr, err := s.Metadata().Translations(ctx(), []string{m1.ID, m2.ID, "not-an-id"})
	must(t, err)
	if len(tr[m1.ID]) != 2 || len(tr[m2.ID]) != 0 || tr[m1.ID][1].Language != "sk" || tr[m1.ID][1].Overview != "Čihiro…" {
		t.Fatalf("translations: %+v", tr)
	}
	// Replacing them drops the old ones; deleting the item drops them all.
	must(t, s.InTx(ctx(), func(r db.Repos) error {
		return r.Metadata().SetTranslations(ctx(), m1.ID, []domain.Translation{{Language: "de", Title: "Chihiros Reise ins Zauberland"}})
	}))
	if tr, _ = s.Metadata().Translations(ctx(), []string{m1.ID}); len(tr[m1.ID]) != 1 || tr[m1.ID][0].Language != "de" {
		t.Fatalf("after replacing: %+v", tr)
	}
	if tr, _ = s.Metadata().Translations(ctx(), nil); len(tr) != 0 {
		t.Fatalf("no ids: %+v", tr)
	}

	// Genre names per language, matched to the stored genres by folded name.
	must(t, s.InTx(ctx(), func(r db.Repos) error {
		return r.Metadata().SetItemTags(ctx(), m2.ID, "genre", []string{"Crime", "Drama"})
	}))
	setNames := func(language string, names map[string]string) {
		t.Helper()
		must(t, s.InTx(ctx(), func(r db.Repos) error { return r.Metadata().SetTagTranslations(ctx(), "genre", language, names) }))
	}
	setNames("sk", map[string]string{"crime": "Krimi", "Drama": "Dráma", "Western": "Western"})
	setNames("cs", map[string]string{"Drama": "Drama"})
	gt, err := s.Metadata().TagTranslations(ctx(), "genre")
	must(t, err)
	if len(gt) != 2 || gt["Crime"]["sk"] != "Krimi" || gt["Drama"]["sk"] != "Dráma" || gt["Drama"]["cs"] != "Drama" {
		t.Fatalf("genre names: %+v", gt)
	}
	// A language's names are replaced as a whole; other languages stay.
	setNames("sk", map[string]string{"Drama": "Dráma"})
	if gt, _ = s.Metadata().TagTranslations(ctx(), "genre"); len(gt) != 1 || len(gt["Drama"]) != 2 || gt["Crime"] != nil {
		t.Fatalf("after replacing Slovak: %+v", gt)
	}
	if gt, _ = s.Metadata().TagTranslations(ctx(), "studio"); len(gt) != 0 {
		t.Fatalf("studios: %+v", gt)
	}
}
