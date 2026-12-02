// Package lang lists the languages Muncher speaks, and how a viewer's
// language falls back when a title has no text in it: Slovak and Czech stand
// in for each other, then English.
package lang

import "strings"

// Language is one language of the interface and of metadata.
type Language struct {
	Code    string `json:"code"`    // two-letter code: "sk"
	Name    string `json:"name"`    // in the language itself: "Slovenčina"
	English string `json:"english"` // "Slovak"
	// Region is the country whose variant TMDb is asked for ("pt" → BR).
	Region string `json:"-"`
}

// Supported are the languages, English first.
var Supported = []Language{
	{"en", "English", "English", "US"},
	{"sk", "Slovenčina", "Slovak", "SK"},
	{"cs", "Čeština", "Czech", "CZ"},
	{"de", "Deutsch", "German", "DE"},
	{"fr", "Français", "French", "FR"},
	{"es", "Español", "Spanish", "ES"},
	{"it", "Italiano", "Italian", "IT"},
	{"pt", "Português", "Portuguese", "BR"},
	{"pl", "Polski", "Polish", "PL"},
	{"nl", "Nederlands", "Dutch", "NL"},
	{"hu", "Magyar", "Hungarian", "HU"},
	{"ru", "Русский", "Russian", "RU"},
	{"uk", "Українська", "Ukrainian", "UA"},
	{"tr", "Türkçe", "Turkish", "TR"},
	{"zh", "中文", "Chinese", "CN"},
	{"ja", "日本語", "Japanese", "JP"},
	{"ko", "한국어", "Korean", "KR"},
}

// Find returns a supported language by code.
func Find(code string) (Language, bool) {
	for _, l := range Supported {
		if l.Code == code {
			return l, true
		}
	}
	return Language{}, false
}

// Valid reports whether code is a supported language.
func Valid(code string) bool { _, ok := Find(code); return ok }

// Of returns the two-letter code of a language tag: "sk-SK" → "sk".
func Of(tag string) string {
	code, _, _ := strings.Cut(strings.TrimSpace(tag), "-")
	return strings.ToLower(code)
}

// Neighbour is a language close enough to stand in for code: Slovak for
// Czech and Czech for Slovak ("" for the others).
func Neighbour(code string) string {
	switch code {
	case "sk":
		return "cs"
	case "cs":
		return "sk"
	}
	return ""
}

// Chain is the order a viewer's text is looked for in: their language, its
// neighbour, then English.
func Chain(code string) []string {
	out := []string{}
	if code != "" {
		out = append(out, code)
	}
	if n := Neighbour(code); n != "" {
		out = append(out, n)
	}
	if code != "en" {
		out = append(out, "en")
	}
	return out
}

// TMDb is the language tag TMDb is asked with: "sk-SK", "pt-BR".
func TMDb(code string) string {
	if l, ok := Find(code); ok {
		return l.Code + "-" + l.Region
	}
	return code
}

// Wanted lists the languages metadata is kept in besides the server's own:
// every chain of the users' languages, without the server's language.
func Wanted(server string, users []string) []string {
	seen := map[string]bool{server: true}
	out := []string{}
	for _, u := range append(append([]string{}, users...), server) {
		for _, c := range Chain(u) {
			if !seen[c] && Valid(c) {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	return out
}
