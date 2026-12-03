package metadata

import (
	"os"
	"strconv"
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

// A film between two seasons: season 2 is the series after the film, and
// the watch order puts the film between them, with the side story marked.
func TestAnimeFilmBetweenSeasonsAndWatchOrder(t *testing.T) {
	g := newRig(t, domain.LibraryAnime)
	t.Setenv("MUNCHER_ANILIST_URL", strings.TrimSuffix(os.Getenv("MUNCHER_TMDB_URL"), "/3")+"/anilist")
	g.file("Demon Slayer (2019)/Season 1/Demon Slayer - S01E01.mkv")
	g.file("Demon Slayer (2019)/Season 2/Demon Slayer - S02E01.mkv")
	g.file("Demon Slayer (2019)/Demon Slayer Mugen Train.mkv")
	g.scanAndRefresh()

	show := g.find("Demon Slayer: Kimetsu no Yaiba")
	seasons, err := g.store.Metadata().Children(bg, show.ID)
	if err != nil || len(seasons) != 2 {
		t.Fatalf("seasons: %v %v", seasons, err)
	}
	if seasons[1].Overview != "The Sound Hashira's mission." {
		t.Fatalf("season 2 is not the series after the film: %q", seasons[1].Overview)
	}
	film := g.find("Demon Slayer: Kimetsu no Yaiba the Movie: Mugen Train")
	if ids, _ := g.store.Metadata().ExternalIDs(bg, film.ID); ids[ProviderAniList] != "112151" || film.Kind != domain.ItemMovie {
		t.Fatalf("film: %v %s", ids, film.Kind)
	}

	order, err := g.ref.AnimeWatchOrder(bg, 142329, AnimeTitlesEnglish) // from the last season back
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range order {
		s := strconv.Itoa(e.AniListID) + " " + e.Format
		if e.Side {
			s += " side"
		}
		got = append(got, s)
	}
	want := []string{"101922 TV", "112151 MOVIE", "900001 SPECIAL side", "142329 TV"}
	if strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Fatalf("watch order: %v, want %v", got, want)
	}
	if order[1].Title != "Demon Slayer: Kimetsu no Yaiba the Movie: Mugen Train" || order[1].Year != 2020 {
		t.Fatalf("film entry: %+v", order[1])
	}
	if m := g.ref.AnimeSeasons(bg, 101922, 2); m[101922] != 1 || m[142329] != 2 || len(m) != 2 {
		t.Fatalf("seasons by AniList id: %v", m)
	}
}
