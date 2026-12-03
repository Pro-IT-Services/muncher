// Package ratings turns content ratings from many countries into the
// minimum age they stand for, so one age limit per user works for "PG-13",
// "TV-MA", "FSK 12", "12A" and "-16" alike.
package ratings

import (
	"regexp"
	"strconv"
	"strings"
)

// named maps rating labels (upper case, without a country prefix) to ages.
var named = map[string]int{
	// United States: films, then television.
	"G": 0, "PG": 10, "PG-13": 13, "R": 17, "NC-17": 18,
	"TV-Y": 0, "TV-Y7": 7, "TV-Y7-FV": 7, "TV-G": 0, "TV-PG": 10, "TV-14": 14, "TV-MA": 17,
	// United Kingdom.
	"U": 0, "UC": 0, "12A": 12, "R18": 18,
	// Australia.
	"M": 15, "MA15+": 15, "R18+": 18, "X18+": 18,
	// Canada (its "C" is in byCountry: elsewhere C means adults only).
	"14A": 14, "18A": 18, "A": 18, "E": 0, "C8": 8,
	// Labels that mean different things in different countries, read as
	// their strictest meaning when the country is not known: Mexico's and
	// Argentina's "C", Mexico's "D", "X".
	"C": 18, "D": 18, "X": 18,
	// France, Germany, Netherlands, Nordic and others in words.
	"TOUS PUBLICS": 0, "TP": 0, "AL": 0, "FSK 0": 0, "BTL": 0, "T": 0, "ATP": 0, "L": 0, "APTA": 0,
	"S": 0, "K": 0,
}

// byCountry holds labels whose meaning depends on the country that gave
// them; a rating stored with its country ("MX:C", "CA:C") is read here first.
var byCountry = map[string]map[string]int{
	"CA": {"C": 0, "C8": 8, "G": 0, "PG": 10, "14A": 14, "18A": 18, "R": 18, "A": 18, "E": 0},
	"MX": {"AA": 0, "A": 0, "B": 12, "B15": 15, "C": 18, "D": 18},
	"AR": {"ATP": 0, "SAM 13": 13, "SAM 16": 16, "SAM 18": 18, "C": 18},
}

// Ambiguous reports whether a label's age depends on the country that gave
// it; such labels are stored with their country ("MX:C").
func Ambiguous(label string) bool {
	switch strings.ToUpper(strings.TrimSpace(label)) {
	case "A", "B", "C", "D", "X", "AA", "B15":
		return true
	}
	return false
}

var prefix = regexp.MustCompile(`^[A-Z]{2}[:/\- ]+`)

// A one- or two-digit number that is not part of a longer one (a year).
var digits = regexp.MustCompile(`(?:^|[^0-9])(\d{1,2})(?:[^0-9]|$)`)

// Age returns the minimum age for a rating, and false when the rating is
// empty or not understood ("NR", "Unrated", "Not Rated").
func Age(rating string) (int, bool) {
	r := strings.ToUpper(strings.TrimSpace(rating))
	if r == "" {
		return 0, false
	}
	// "US:PG-13", "DE/12", "SK 12" – the part after a country code.
	if p := prefix.FindString(r); p != "" && len(r) > len(p) {
		if t := byCountry[r[:2]]; t != nil {
			if a, ok := t[strings.TrimSpace(r[len(p):])]; ok {
				return a, true
			}
		}
		if _, ok := named[r]; !ok {
			r = strings.TrimSpace(r[len(p):])
		}
	}
	if a, ok := named[r]; ok {
		return a, true
	}
	switch r {
	case "NR", "UR", "UNRATED", "NOT RATED", "NOT_RATED", "N/A", "TBA", "NONE":
		return 0, false
	}
	// "FSK 12", "12+", "-16", "MA 15", "R13", "PG12", "K-16": the number.
	if m := digits.FindStringSubmatch(r); m != nil {
		n, _ := strconv.Atoi(m[1])
		if n <= 21 {
			return n, true
		}
	}
	return 0, false
}

// Limit is an age limit an admin can choose, with a familiar label.
type Limit struct {
	Age   int    `json:"age"`
	Label string `json:"label"`
}

// Limits are offered in the user editor (no limit is the absence of one).
var Limits = []Limit{
	{0, "All ages (G, TV-Y, U)"},
	{7, "7 and over (TV-Y7)"},
	{10, "10 and over (PG, TV-PG)"},
	{12, "12 and over (12A)"},
	{13, "13 and over (PG-13)"},
	{14, "14 and over (TV-14)"},
	{16, "16 and over"},
	{17, "17 and over (R, TV-MA)"},
}
