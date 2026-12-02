package lang

import (
	"slices"
	"testing"
)

func TestChain(t *testing.T) {
	for code, want := range map[string][]string{
		"sk": {"sk", "cs", "en"},
		"cs": {"cs", "sk", "en"},
		"de": {"de", "en"},
		"en": {"en"},
		"":   {"en"},
	} {
		if got := Chain(code); !slices.Equal(got, want) {
			t.Errorf("Chain(%q) = %v, want %v", code, got, want)
		}
	}
}

func TestWanted(t *testing.T) {
	// A Slovak server with a Czech and a German user keeps Czech (the Czech
	// user, and Slovak's neighbour), German and English besides Slovak.
	if got := Wanted("sk", []string{"cs", "de"}); !slices.Equal(got, []string{"cs", "en", "de"}) {
		t.Fatalf("Wanted = %v", got)
	}
	// An English server with only English users keeps nothing extra.
	if got := Wanted("en", []string{"en"}); len(got) != 0 {
		t.Fatalf("Wanted = %v", got)
	}
	// Unknown codes are ignored.
	if got := Wanted("en", []string{"xx"}); len(got) != 0 {
		t.Fatalf("Wanted = %v", got)
	}
}

func TestTags(t *testing.T) {
	if Of("sk-SK") != "sk" || Of("EN") != "en" || TMDb("pt") != "pt-BR" || TMDb("cs") != "cs-CZ" || !Valid("ko") || Valid("xx") {
		t.Fatal("tags")
	}
}
