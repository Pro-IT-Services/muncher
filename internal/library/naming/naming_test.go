package naming

import "testing"

func TestParseMovie(t *testing.T) {
	cases := []struct {
		rel  string
		want Movie
	}{
		// Plex / Jellyfin convention.
		{"Alien (1979)/Alien (1979).mkv", Movie{Title: "Alien", Year: 1979}},
		{"Alien (1979)/Alien (1979) - 2160p.mkv", Movie{Title: "Alien", Year: 1979, Quality: "2160p"}},
		{"Blade Runner (1982)/Blade Runner (1982) {edition-Final Cut}.mkv", Movie{Title: "Blade Runner", Year: 1982, Edition: "Final Cut"}},
		{"The Matrix (1999) [tmdbid-603]/The Matrix (1999) [tmdbid-603].mp4", Movie{Title: "The Matrix", Year: 1999}},
		// Scene names.
		{"Inception.2010.1080p.BluRay.x264-GRP.mkv", Movie{Title: "Inception", Year: 2010, Quality: "1080p"}},
		{"The.Dark.Knight.2008.2160p.UHD.BluRay.REMUX.HDR.HEVC.mkv", Movie{Title: "The Dark Knight", Year: 2008, Quality: "2160p"}},
		{"Mad_Max_Fury_Road_2015_720p.mkv", Movie{Title: "Mad Max Fury Road", Year: 2015, Quality: "720p"}},
		{"Aliens.1986.Special.Edition.1080p.mkv", Movie{Title: "Aliens", Year: 1986, Edition: "Special Edition", Quality: "1080p"}},
		{"Apocalypse Now (1979) Director's Cut.mkv", Movie{Title: "Apocalypse Now", Year: 1979, Edition: "Director's Cut"}},
		// Titles that are numbers or contain years.
		{"1917 (2019)/1917 (2019).mkv", Movie{Title: "1917", Year: 2019}},
		{"2001 A Space Odyssey (1968).mkv", Movie{Title: "2001 A Space Odyssey", Year: 1968}},
		{"Blade Runner 2049 (2017).mkv", Movie{Title: "Blade Runner 2049", Year: 2017}},
		{"1917.mkv", Movie{Title: "1917"}},
		// Generic file names inside a named folder.
		{"Heat (1995)/movie.mkv", Movie{Title: "Heat", Year: 1995}},
		{"Heat (1995)/heat.1080p.mkv", Movie{Title: "Heat", Year: 1995, Quality: "1080p"}},
		// No year anywhere.
		{"Some Home Video.mp4", Movie{Title: "Some Home Video"}},
		{"Collections/Amélie (2001).mkv", Movie{Title: "Amélie", Year: 2001}},
		// Split files.
		{"Gone with the Wind (1939)/Gone with the Wind (1939) - cd1.avi", Movie{Title: "Gone with the Wind", Year: 1939, Part: 1}},
		{"Gone with the Wind (1939)/Gone with the Wind (1939) part2.avi", Movie{Title: "Gone with the Wind", Year: 1939, Part: 2}},
		{"Lawrence.of.Arabia.1962.Disc2.mkv", Movie{Title: "Lawrence of Arabia", Year: 1962, Part: 2}},
		// Windows separators.
		{`Arrival (2016)\Arrival (2016).mkv`, Movie{Title: "Arrival", Year: 2016}},
	}
	for _, c := range cases {
		got, ok := ParseMovie(c.rel)
		if !ok {
			t.Errorf("%q: not parsed", c.rel)
			continue
		}
		if got != c.want {
			t.Errorf("%q:\n got  %+v\n want %+v", c.rel, got, c.want)
		}
	}
}

func TestParseEpisode(t *testing.T) {
	cases := []struct {
		rel  string
		want Episode
	}{
		// Convention: Show (Year)/Season NN/Show - SxxEyy - Title.ext
		{"Lost (2004)/Season 01/Lost - S01E02 - Pilot (2).mkv", Episode{ShowTitle: "Lost", ShowYear: 2004, Season: 1, Episode: 2, Title: "Pilot (2)"}},
		{"Breaking Bad/Season 5/Breaking.Bad.S05E14.Ozymandias.1080p.WEB-DL.mkv", Episode{ShowTitle: "Breaking Bad", Season: 5, Episode: 14, Title: "Ozymandias"}},
		{"The Office (US)/S02/The Office (US) - s02e01.mkv", Episode{ShowTitle: "The Office (US)", Season: 2, Episode: 1}},
		// Multi-episode files.
		{"Friends/Season 1/Friends - S01E16E17.mkv", Episode{ShowTitle: "Friends", Season: 1, Episode: 16, EpisodeEnd: 17}},
		{"Friends/Season 1/Friends - S01E16-E17 - The One with Two Parts.mkv", Episode{ShowTitle: "Friends", Season: 1, Episode: 16, EpisodeEnd: 17, Title: "The One with Two Parts"}},
		{"Friends/Season 1/Friends.S01E16-17.mkv", Episode{ShowTitle: "Friends", Season: 1, Episode: 16, EpisodeEnd: 17}},
		// 1x02 style.
		{"Firefly/Firefly - 1x02 - The Train Job.avi", Episode{ShowTitle: "Firefly", Season: 1, Episode: 2, Title: "The Train Job"}},
		// Files straight in the library root.
		{"Severance.S02E03.2160p.ATVP.WEB-DL.mkv", Episode{ShowTitle: "Severance", Season: 2, Episode: 3}},
		{"Doctor.Who.2005.S01E01.Rose.mkv", Episode{ShowTitle: "Doctor Who", ShowYear: 2005, Season: 1, Episode: 1, Title: "Rose"}},
		// Specials.
		{"Sherlock/Specials/Sherlock - S00E01 - The Abominable Bride.mkv", Episode{ShowTitle: "Sherlock", Season: 0, Episode: 1, Title: "The Abominable Bride"}},
		// Season folder plus bare episode numbers.
		{"Planet Earth/Season 1/02 - Mountains.mkv", Episode{ShowTitle: "Planet Earth", Season: 1, Episode: 2, Title: "Mountains"}},
		{"Planet Earth/Season 1/Episode 3.mkv", Episode{ShowTitle: "Planet Earth", Season: 1, Episode: 3}},
		// Date-based shows.
		{"The Daily Show/The Daily Show 2024-03-15 Guest Name.mp4", Episode{ShowTitle: "The Daily Show", Season: 2024, AirDate: "2024-03-15", Title: "Guest Name"}},
		// Anime-style absolute numbering.
		{"One Piece/[Group] One Piece - 1071 [1080p].mkv", Episode{ShowTitle: "One Piece", Season: 1, Episode: 1071, Absolute: true}},
		{"Frieren/Frieren - 12v2 [1080p].mkv", Episode{ShowTitle: "Frieren", Season: 1, Episode: 12, Absolute: true}},
		// Fansub releases straight in the library root, and seasons in the title.
		{"[SubsPlease] Sousou no Frieren - 05 (1080p) [A1B2C3D4].mkv", Episode{ShowTitle: "Sousou no Frieren", Season: 1, Episode: 5, Absolute: true}},
		{"Mushoku Tensei/[SubsPlease] Mushoku Tensei S2 - 05 (1080p).mkv", Episode{ShowTitle: "Mushoku Tensei", Season: 2, Episode: 5}},
		{"[Erai-raws] Kimetsu no Yaiba 2nd Season - 03 [1080p].mkv", Episode{ShowTitle: "Kimetsu no Yaiba", Season: 2, Episode: 3}},
		{"Vinland Saga/Vinland Saga Season 2 - 24.mkv", Episode{ShowTitle: "Vinland Saga", Season: 2, Episode: 24}},
		// Show ids in the folder name.
		{"Dark (2017) [tvdbid-334824]/Season 2/Dark - S02E01.mkv", Episode{ShowTitle: "Dark", ShowYear: 2017, Season: 2, Episode: 1}},
	}
	for _, c := range cases {
		got, ok := ParseEpisode(c.rel)
		if !ok {
			t.Errorf("%q: not parsed", c.rel)
			continue
		}
		if got != c.want {
			t.Errorf("%q:\n got  %+v\n want %+v", c.rel, got, c.want)
		}
	}
	// Not episodes: a year after the dash, an anime film, a plain movie.
	for _, bad := range []string{"Random Show/random file.mkv", "notes.mkv", "Akira/Akira - 1988.mkv",
		"[Group] Kimi no Na wa (2016) [1080p].mkv", "Spirited Away (2001)/Spirited Away (2001).mkv", "Naruto - 50.mkv"} {
		if got, ok := ParseEpisode(bad); ok {
			t.Errorf("%q parsed as %+v", bad, got)
		}
	}
}

func TestSortTitleAndNormalize(t *testing.T) {
	if SortTitle("The Matrix") != "matrix" || SortTitle("A Bug's Life") != "bug's life" || SortTitle("Them") != "them" {
		t.Error("SortTitle")
	}
	if SortTitle("'Salem's Lot") != "salem's lot" {
		t.Errorf("SortTitle punctuation: %q", SortTitle("'Salem's Lot"))
	}
	if Normalize("Ocean's Eleven") != Normalize("Oceans  Eleven") || Normalize("Spider-Man: No Way Home") != "spider man no way home" {
		t.Errorf("Normalize: %q", Normalize("Spider-Man: No Way Home"))
	}
}

func TestMatchSubtitle(t *testing.T) {
	cases := []struct {
		stem, sub string
		ok        bool
		want      Subtitle
	}{
		{"Alien (1979)", "Alien (1979).srt", true, Subtitle{}},
		{"Alien (1979)", "Alien (1979).en.srt", true, Subtitle{Language: "en"}},
		{"Alien (1979)", "Alien (1979).slk.forced.srt", true, Subtitle{Language: "slk", Forced: true}},
		{"Alien (1979)", "Alien (1979).English.SDH.srt", true, Subtitle{Language: "English", SDH: true}},
		{"Alien (1979)", "alien (1979).CS.default.srt", true, Subtitle{Language: "CS", Default: true}},
		{"Alien", "Aliens.srt", false, Subtitle{}},
		{"Alien", "Other.srt", false, Subtitle{}},
	}
	for _, c := range cases {
		got, ok := MatchSubtitle(c.stem, c.sub)
		if ok != c.ok || got != c.want {
			t.Errorf("%q / %q: got %+v %v", c.stem, c.sub, got, ok)
		}
	}
}

func TestFilters(t *testing.T) {
	if !IsVideo("a.MKV") || IsVideo("a.nfo") || !IsSubtitle("a.SRT") {
		t.Error("extension checks")
	}
	if !IgnoredDir("@eaDir") || !IgnoredDir(".hidden") || !IgnoredDir("Extras") || IgnoredDir("Season 1") {
		t.Error("ignored dirs")
	}
	if !IsSample("movie-sample.mkv") || !IsSample("Sample.mkv") || IsSample("Samples of Life (2010).mkv") {
		t.Error("sample detection")
	}
}

func TestIsExtra(t *testing.T) {
	for _, name := range []string{
		"tvshow-trailer.mp4", "trailer.mp4", "Trailer 2.mkv", "teaser.mkv", "movie-trailer.mkv",
		"Interstellar (2014)-trailer.mkv", "Interstellar (2014).trailer.mp4", "Interstellar (2014)_teaser2.mp4",
		"Interstellar (2014) Trailer.mp4", "Interstellar (2014)-trailer [1080p].mkv", "Dune (2021)-teaser (2).mp4",
		"Dune (2021)-behindthescenes.mkv", "Dune (2021)-deleted.mkv", "Dune (2021)-featurette.mkv",
		"Dune (2021)-interview.mkv", "Dune (2021)-scene.mkv", "Dune (2021)-short.mkv", "Dune (2021)-other.mkv",
		"theme.mp4", "backdrop.mkv",
	} {
		if !IsExtra(name) {
			t.Errorf("%q is an extra", name)
		}
	}
	for _, name := range []string{
		"The Big Short (2015).mkv", "The Others (2001).mkv", "The Other Guys (2010).mkv", "Short Circuit (1986).mkv",
		"Show.S01E05.The.Other.mkv", "Show.S01E05.Deleted.mkv", "Show - S01E02 - The Interview.mkv",
		"Am I Actually the Strongest - S01E01.mkv", "Trailer Park Boys - S01E01.mkv", "Teaser Town (2019).mkv",
		"[SubsPlease] Sousou no Frieren - 01 (1080p).mkv", "Naruto the Movie (2004).mkv", "Theme Park (2020).mkv",
	} {
		if IsExtra(name) {
			t.Errorf("%q is not an extra", name)
		}
	}
}

func TestFoldAndSearchText(t *testing.T) {
	cases := map[string]string{
		"Amélie":                  "amelie",
		"Šťastný Žltý Ďateľ":      "stastny zlty datel",
		"Ocean's Eleven":          "oceans eleven",
		"Spider-Man: No Way Home": "spider man no way home",
		"Ærøskøbing Łódź":         "aeroskobing lodz",
		"Straße":                  "strasse",
	}
	for in, want := range cases {
		if got := Fold(in); got != want {
			t.Errorf("Fold(%q) = %q, want %q", in, got, want)
		}
	}
	if got := SearchText("Amélie", "Le Fabuleux Destin d'Amélie Poulain", "Amelie"); got != "amelie le fabuleux destin damelie poulain" {
		t.Errorf("SearchText = %q", got)
	}
}

func TestFutureYearsAreTitleWords(t *testing.T) {
	for rel, want := range map[string]Movie{
		"Blade.Runner.2049.2017.mkv":   {Title: "Blade Runner 2049", Year: 2017},
		"Blade Runner 2049 (2017).mkv": {Title: "Blade Runner 2049", Year: 2017},
		"Blade Runner 2049.mkv":        {Title: "Blade Runner 2049"},
		"2012 (2009).mkv":              {Title: "2012", Year: 2009},
	} {
		if got, _ := ParseMovie(rel); got != want {
			t.Errorf("%q: got %+v want %+v", rel, got, want)
		}
	}
}
