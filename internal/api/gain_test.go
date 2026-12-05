package api

import "testing"

func TestGainFilter(t *testing.T) {
	cases := map[float64]string{
		-6.5: "volume=-6.50dB:precision=float",
		4:    "volume=4.00dB:precision=float,alimiter=limit=0.97:level=0",
	}
	for db, want := range cases {
		if got := gainFilter(db); got != want {
			t.Errorf("%v dB: %q, want %q", db, got, want)
		}
	}
}
