package tmdbfake

import "strings"

// Translations of a few catalogue entries, as TMDb gives them: language
// (with region) → title, overview, tagline.
var (
	movieTranslations = map[int]map[string][3]string{
		949: {
			"sk-SK": {"Nástraha", "Profesionálny zlodej a policajt sa stretnú v Los Angeles.", ""},
			"cs-CZ": {"Nelítostný souboj", "Profesionální zloděj a policista se střetnou v Los Angeles.", "Nelítostný souboj začíná."},
			"de-DE": {"Heat", "", ""},
		},
	}
	showTranslations = map[int]map[string][3]string{
		4607: {
			"sk-SK": {"Stratení", "Preživší leteckej havárie musia spolupracovať.", ""},
			"cs-CZ": {"Ztraceni", "Přeživší letecké havárie musí spolupracovat.", ""},
		},
	}
	// Episode names by show, season and language. Slovak has only the
	// first; TMDb's generic name stands in for the second, as it does.
	episodeTranslations = map[int]map[int]map[string][]string{
		4607: {1: {
			"sk-SK": {"Pilot (1. časť)", "Epizóda 2"},
			"cs-CZ": {"Pilot (1. část)", "Pilot (2. část)"},
		}},
	}
)

// translationsJSON is the "translations" a movie or show is answered with.
func translationsJSON(table map[string][3]string, show bool) map[string]any {
	list := []map[string]any{}
	for tag, t := range table {
		langCode, region, _ := strings.Cut(tag, "-")
		data := map[string]any{"overview": t[1], "tagline": t[2], "homepage": ""}
		if show {
			data["name"] = t[0]
		} else {
			data["title"] = t[0]
		}
		list = append(list, map[string]any{"iso_639_1": langCode, "iso_3166_1": region, "data": data})
	}
	return map[string]any{"translations": list}
}

// episodeName gives an episode's name in a language, if translated.
func episodeName(show, season, episode int, language string) (string, bool) {
	names := episodeTranslations[show][season][language]
	if episode >= 1 && episode <= len(names) {
		return names[episode-1], true
	}
	return "", false
}

// genreNames are TMDb's genre lists (ids as TMDb's) in a few languages; other
// languages get English, as TMDb answers for names it lacks.
var genreNames = map[string]map[int]string{
	"en": {28: "Action", 80: "Crime", 18: "Drama", 27: "Horror", 878: "Science Fiction", 10752: "War", 36: "History",
		9648: "Mystery", 10759: "Action & Adventure", 10765: "Sci-Fi & Fantasy"},
	"sk": {28: "Akčný", 80: "Krimi", 18: "Dráma", 27: "Horor", 878: "Sci-Fi", 10752: "Vojnový", 36: "Historický",
		9648: "Záhadný", 10759: "Akčný a dobrodružný", 10765: "Sci-Fi a fantasy"},
	"cs": {28: "Akční", 80: "Krimi", 18: "Drama", 27: "Horor", 878: "Sci-Fi", 10752: "Válečný", 36: "Historický",
		9648: "Mysteriózní", 10759: "Akční a dobrodružný", 10765: "Sci-Fi a fantasy"},
}

// genreList answers /genre/{movie,tv}/list.
func genreList(kind, language string) map[string]any {
	code, _, _ := strings.Cut(language, "-")
	names, ok := genreNames[code]
	if !ok {
		names = genreNames["en"]
	}
	tvOnly := map[int]bool{10759: true, 10765: true}
	movieOnly := map[int]bool{28: true, 27: true, 878: true, 10752: true, 36: true}
	list := []map[string]any{}
	for id, name := range names {
		if (kind == "movie" && tvOnly[id]) || (kind == "tv" && movieOnly[id]) {
			continue
		}
		list = append(list, map[string]any{"id": id, "name": name})
	}
	return map[string]any{"genres": list}
}
