package api

import (
	"testing"

	"muncher/internal/domain"
	"muncher/internal/lang"
)

// A viewer's text falls back from their language to its neighbour (Slovak
// and Czech), then English, then the item's own text, field by field.
func TestLocalizerFallback(t *testing.T) {
	tr := map[string][]domain.Translation{
		"film": {
			{Language: "sk", Title: "Nástraha"},
			{Language: "cs", Title: "Nelítostný souboj", Overview: "Český popis."},
		},
		"show": {{Language: "en", Title: "Lost", Overview: "English text."}},
	}
	server := "de" // the items' own text is German
	l := func(viewer string) *localizer { return &localizer{chain: lang.Chain(viewer), server: server, tr: tr} }

	cases := []struct {
		viewer, id, own, field, want string
	}{
		{"sk", "film", "Heat (de)", "title", "Nástraha"},
		{"sk", "film", "Deutsch.", "overview", "Český popis."}, // Slovak has none: Czech
		{"cs", "film", "Heat (de)", "title", "Nelítostný souboj"},
		{"pl", "film", "Heat (de)", "title", "Heat (de)"}, // no Polish, no English: the item's own
		{"pl", "show", "Lost (de)", "title", "Lost"},      // English before the item's own
		{"sk", "show", "Deutsch.", "overview", "English text."},
		{"de", "film", "Heat (de)", "title", "Heat (de)"}, // the server's language
	}
	for _, c := range cases {
		var got string
		if c.field == "title" {
			got = l(c.viewer).title(c.id, c.own)
		} else {
			got = l(c.viewer).overview(c.id, c.own)
		}
		if got != c.want {
			t.Errorf("%s viewer, %s %s: %q, want %q", c.viewer, c.id, c.field, got, c.want)
		}
	}
	// No localizer (the viewer reads the server's language): the item's own.
	var none *localizer
	if none.title("film", "Heat") != "Heat" {
		t.Fatal("nil localizer")
	}
}

// Genres follow the viewer's chain like item text, and a name an app was
// shown leads back to the stored genre for filtering.
func TestGenreNames(t *testing.T) {
	names := map[string]map[string]string{
		"Crime":  {"sk": "Krimi", "cs": "Krimi"},
		"Action": {"cs": "Akční"},
		"Drama":  {"sk": "Dráma"},
	}
	sk := &genreNames{chain: lang.Chain("sk"), server: "en", names: names}
	for stored, want := range map[string]string{"Crime": "Krimi", "Action": "Akční", "Drama": "Dráma", "Western": "Western"} {
		if got := sk.name(stored); got != want {
			t.Errorf("sk %s: %q, want %q", stored, got, want)
		}
	}
	if got := sk.stored("dráma"); got != "Drama" {
		t.Errorf("stored(dráma) = %q", got)
	}
	if got := sk.stored("Western"); got != "Western" {
		t.Errorf("stored(Western) = %q", got)
	}
	var none *genreNames
	if none.name("Crime") != "Crime" || none.stored("Krimi") != "Krimi" {
		t.Error("nil genreNames changed a name")
	}
}
