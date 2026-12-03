package ratings

import "testing"

func TestAge(t *testing.T) {
	cases := map[string]int{
		"G": 0, "PG": 10, "PG-13": 13, "R": 17, "NC-17": 18, "US:PG-13": 13, "us:r": 17,
		"TV-Y": 0, "TV-Y7": 7, "TV-PG": 10, "TV-14": 14, "TV-MA": 17,
		"U": 0, "12A": 12, "15": 15, "18": 18, "R18": 18,
		"FSK 0": 0, "FSK 12": 12, "DE:16": 16, "DE/18": 18, "-12": 12, "16+": 16, "SK 7": 7,
		"MA15+": 15, "M": 15, "Tous publics": 0, "K-16": 16, " 12 ": 12,
		// The same label, different countries; without one, the strictest.
		"MX:C": 18, "AR:C": 18, "CA:C": 0, "C": 18, "MX:A": 0, "MX:B15": 15, "CA:R": 18,
	}
	for in, want := range cases {
		got, ok := Age(in)
		if !ok || got != want {
			t.Errorf("%q: got %d %v, want %d", in, got, ok, want)
		}
	}
	for _, unknown := range []string{"", "NR", "Unrated", "Not Rated", "N/A", "Approved", "2001"} {
		if a, ok := Age(unknown); ok {
			t.Errorf("%q should be unknown, got %d", unknown, a)
		}
	}
}
