package metadata

import (
	"os"
	"strings"
	"testing"

	"muncher/internal/domain"
)

// An anime library takes its details from AniList: series with their
// seasons (following AniList's sequels) and films, in English or romaji.
func TestAnimeLibrary(t *testing.T) {
	g := newRig(t, domain.LibraryAnime)
	t.Setenv("MUNCHER_ANILIST_URL", strings.TrimSuffix(os.Getenv("MUNCHER_TMDB_URL"), "/3")+"/anilist")
	g.file("Frieren/Season 1/[SubsPlease] Sousou no Frieren - 01 (1080p).mkv")
	g.file("Frieren/Season 1/[SubsPlease] Sousou no Frieren - 02 (1080p).mkv")
	g.file("Frieren/Season 2/[SubsPlease] Sousou no Frieren S2 - 01 (1080p).mkv")
	g.file("[Group] Kimi no Na wa (2016) [1080p].mkv")
	g.scanAndRefresh()

	show := g.find("Frieren: Beyond Journey's End")
	ids, err := g.store.Metadata().ExternalIDs(bg, show.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ids[ProviderAniList] != "154587" || ids["mal"] != "52991" || show.MatchState != domain.MatchMatched {
		t.Fatalf("show match: %v %s", ids, show.MatchState)
	}
	if show.OriginalTitle != "葬送のフリーレン" || strings.Contains(show.Overview, "Source") || !strings.HasPrefix(show.Overview, "The adventure") {
		t.Fatalf("show details: %q %q", show.OriginalTitle, show.Overview)
	}
	if img := g.selected(show.ID, "poster"); img == nil || img.Provider != ProviderAniList {
		t.Fatalf("poster: %+v", img)
	}
	credits, err := g.store.Metadata().ItemCredits(bg, show.ID)
	if err != nil {
		t.Fatal(err)
	}
	voice := false
	for _, c := range credits {
		voice = voice || (c.Role == "actor" && c.Character == "Frieren")
	}
	if !voice {
		t.Fatalf("no voice cast: %+v", credits)
	}

	// Season 2 is AniList's sequel entry; season 1's episodes carry the
	// titles AniList knows.
	seasons, err := g.store.Metadata().Children(bg, show.ID)
	if err != nil || len(seasons) != 2 {
		t.Fatalf("seasons: %v %v", seasons, err)
	}
	if seasons[1].Overview != "The second season of Frieren." || seasons[1].Title != "Season 2" {
		t.Fatalf("season 2: %q %q", seasons[1].Title, seasons[1].Overview)
	}
	eps, err := g.store.Metadata().Children(bg, seasons[0].ID)
	if err != nil || len(eps) != 2 {
		t.Fatalf("episodes: %v %v", eps, err)
	}
	if eps[0].Title != "The Journey's End" {
		t.Fatalf("episode 1: %q", eps[0].Title)
	}

	film := g.find("Your Name.")
	if ids, _ := g.store.Metadata().ExternalIDs(bg, film.ID); ids[ProviderAniList] != "21519" || film.Kind != domain.ItemMovie {
		t.Fatalf("film: %v %s", ids, film.Kind)
	}

	// Romaji names, as many anime fans prefer.
	if err := SetAnimeTitles(g.lib, AnimeTitlesRomaji); err != nil {
		t.Fatal(err)
	}
	if err := g.store.Libraries().Update(bg, g.lib); err != nil {
		t.Fatal(err)
	}
	if err := g.ref.RefreshLibrary(bg, LibraryPayload{LibraryID: g.lib.ID, All: true}, nil); err != nil {
		t.Fatal(err)
	}
	g.find("Sousou no Frieren")
	g.find("Kimi no Na wa.")
}
