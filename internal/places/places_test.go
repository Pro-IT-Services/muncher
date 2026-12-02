package places

import (
	"math"
	"testing"
)

func TestLookup(t *testing.T) {
	cases := []struct {
		lat, lon          float64
		city, region, cty string
	}{
		{48.1440, 17.1130, "Bratislava", "Bratislava Region", "Slovakia"}, // the old town
		{40.7580, -73.9855, "Manhattan", "New York", "United States"},     // Times Square
		{-33.8568, 151.2153, "Sydney", "New South Wales", "Australia"},    // the Opera House
		{64.1466, -21.9426, "Reykjavík", "Capital Region", "Iceland"},
	}
	for _, c := range cases {
		p, ok := Lookup(c.lat, c.lon)
		if !ok || p.City != c.city || p.Region != c.region || p.Country != c.cty {
			t.Errorf("%v,%v: %+v %v, want %s / %s / %s", c.lat, c.lon, p, ok, c.city, c.region, c.cty)
		}
	}
	// Across the antimeridian: Fiji's Taveuni (179.9) near Labasa's neighbours.
	if p, ok := Lookup(-16.43, 179.37); !ok || p.Country != "Fiji" {
		t.Errorf("Fiji: %+v %v", p, ok)
	}
	// Mid-ocean, null island and nonsense: no place.
	for _, pos := range [][2]float64{{-40, -120}, {0, 0}, {95, 10}, {math.NaN(), 1}} {
		if p, ok := Lookup(pos[0], pos[1]); ok {
			t.Errorf("%v: %+v", pos, p)
		}
	}
}

func BenchmarkLookup(b *testing.B) {
	Lookup(48, 17)
	for i := 0; i < b.N; i++ {
		Lookup(48.1+float64(i%100)/1000, 17.1)
	}
}
