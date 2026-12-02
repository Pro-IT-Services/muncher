package metadata

import (
	"strings"
	"testing"

	"muncher/internal/domain"
)

func translationOf(ts []domain.Translation, code string) (domain.Translation, bool) {
	for _, t := range ts {
		if t.Language == code {
			return t, true
		}
	}
	return domain.Translation{}, false
}

// On an English server with a Slovak user, titles are kept in Slovak and in
// Czech (Slovak's stand-in) as well; Czech titles are found by search.
func TestTranslationsKept(t *testing.T) {
	g := newRig(t, domain.LibraryMovies)
	if err := g.store.Users().SetLanguage(bg, g.user.ID, "sk"); err != nil {
		t.Fatal(err)
	}
	g.file("Heat (1995)/Heat (1995).mkv")
	g.scanAndRefresh()
	heat := g.find("Heat")
	tr, err := g.store.Metadata().Translations(bg, []string{heat.ID})
	if err != nil {
		t.Fatal(err)
	}
	sk, ok1 := translationOf(tr[heat.ID], "sk")
	cs, ok2 := translationOf(tr[heat.ID], "cs")
	if !ok1 || !ok2 || sk.Title != "Nástraha" || cs.Tagline != "Nelítostný souboj začíná." || len(tr[heat.ID]) != 2 {
		t.Fatalf("translations: %+v", tr[heat.ID])
	}
	if _, ok := translationOf(tr[heat.ID], "de"); ok {
		t.Fatal("German is kept although no one reads it")
	}
	if !strings.Contains(heat.SearchText, "nelitostny") {
		t.Fatalf("search text: %q", heat.SearchText)
	}
	// Genres are named in Slovak and Czech too, from TMDb's genre lists.
	gt, err := g.store.Metadata().TagTranslations(bg, "genre")
	if err != nil {
		t.Fatal(err)
	}
	if gt["Crime"]["sk"] != "Krimi" || gt["Action"]["sk"] != "Akčný" || gt["Action"]["cs"] != "Akční" || gt["Drama"]["sk"] != "Dráma" {
		t.Fatalf("genre names: %+v", gt)
	}
	if _, ok := gt["Drama"]["cs"]; ok {
		t.Fatal("a name the same as the server's was kept")
	}
	if _, ok := gt["Crime"]["de"]; ok {
		t.Fatal("German genre names are kept although no one reads it")
	}
}

// Episodes get their names per language; TMDb's generic names ("Epizóda 2")
// are left out so the viewer's fallback language can fill them.
func TestEpisodeTranslations(t *testing.T) {
	g := newRig(t, domain.LibraryShows)
	if err := g.store.Users().SetLanguage(bg, g.user.ID, "sk"); err != nil {
		t.Fatal(err)
	}
	g.file("Lost (2004)/Season 01/Lost - S01E01.mkv")
	g.file("Lost (2004)/Season 01/Lost - S01E02.mkv")
	g.scanAndRefresh()
	show := g.find("Lost")
	seasons, err := g.store.Metadata().Children(bg, show.ID)
	if err != nil || len(seasons) != 1 {
		t.Fatalf("seasons: %v %v", seasons, err)
	}
	eps, err := g.store.Metadata().Children(bg, seasons[0].ID)
	if err != nil || len(eps) != 2 {
		t.Fatalf("episodes: %v %v", eps, err)
	}
	tr, err := g.store.Metadata().Translations(bg, []string{show.ID, eps[0].ID, eps[1].ID})
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := translationOf(tr[show.ID], "sk"); !ok || s.Title != "Stratení" {
		t.Fatalf("show: %+v", tr[show.ID])
	}
	if e, ok := translationOf(tr[eps[0].ID], "sk"); !ok || e.Title != "Pilot (1. časť)" {
		t.Fatalf("episode 1: %+v", tr[eps[0].ID])
	}
	if e, ok := translationOf(tr[eps[1].ID], "sk"); ok && e.Title != "" {
		t.Fatalf("a generic episode name was kept: %+v", e)
	}
	if e, ok := translationOf(tr[eps[1].ID], "cs"); !ok || e.Title != "Pilot (2. část)" {
		t.Fatalf("episode 2 in Czech: %+v", tr[eps[1].ID])
	}
}
