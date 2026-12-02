// Package places names the place a photo was taken from its GPS position,
// without asking anyone: an embedded list of the world's cities over
// 15,000 people (from GeoNames, https://www.geonames.org/, CC BY 4.0;
// rebuilt with scripts/gen-places) and a nearest-city search.
package places

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"math"
	"strconv"
	"strings"
	"sync"
)

//go:embed places.tsv.gz
var data []byte

// Attribution is the credit GeoNames' licence asks for.
const Attribution = "Place names from GeoNames (geonames.org), CC BY 4.0"

// Place is where a photo was taken. City is empty when no city is near.
type Place struct {
	City        string `json:"city,omitempty"`
	Region      string `json:"region,omitempty"`
	Country     string `json:"country"`
	CountryCode string `json:"countryCode"`
}

type city struct {
	lat, lon     float64
	name, cc, rc string
}

type index struct {
	cells     map[int][]int
	cities    []city
	countries map[string]string
	regions   map[string]string
}

var (
	once sync.Once
	idx  *index
)

func cell(lat, lon float64) int {
	return int(math.Floor(lat)+90)*1000 + int(math.Floor(lon)+180)
}

func load() {
	ix := &index{cells: map[int][]int{}, countries: map[string]string{}, regions: map[string]string{}}
	idx = ix
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return
	}
	sc := bufio.NewScanner(zr)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		switch {
		case f[0] == "C" && len(f) == 3:
			ix.countries[f[1]] = f[2]
		case f[0] == "R" && len(f) == 3:
			ix.regions[f[1]] = f[2]
		case f[0] == "P" && len(f) == 6:
			lat, err1 := strconv.ParseFloat(f[1], 64)
			lon, err2 := strconv.ParseFloat(f[2], 64)
			if err1 != nil || err2 != nil {
				continue
			}
			ix.cities = append(ix.cities, city{lat, lon, f[3], f[4], f[5]})
			c := cell(lat, lon)
			ix.cells[c] = append(ix.cells[c], len(ix.cities)-1)
		}
	}
}

// distanceKm is the great-circle distance between two points.
func distanceKm(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371.0
	p1, p2 := lat1*math.Pi/180, lat2*math.Pi/180
	dp, dl := p2-p1, (lon2-lon1)*math.Pi/180
	a := math.Sin(dp/2)*math.Sin(dp/2) + math.Cos(p1)*math.Cos(p2)*math.Sin(dl/2)*math.Sin(dl/2)
	return 2 * r * math.Asin(math.Min(1, math.Sqrt(a)))
}

// The nearest city names the place when it is this close; further away,
// only its region and country do.
const (
	cityKm    = 40.0
	regionKm  = 150.0
	searchDeg = 2
)

// Lookup names the place at a position; ok is false far from any city
// (at sea, in a desert) or for a position that is not one.
func Lookup(lat, lon float64) (Place, bool) {
	if math.IsNaN(lat) || math.IsNaN(lon) || lat < -90 || lat > 90 || lon < -180 || lon > 180 || (lat == 0 && lon == 0) {
		return Place{}, false
	}
	once.Do(load)
	best, bestKm := -1, math.Inf(1)
	for dy := -searchDeg; dy <= searchDeg; dy++ {
		for dx := -searchDeg; dx <= searchDeg; dx++ {
			lo := lon + float64(dx)
			if lo < -180 {
				lo += 360
			} else if lo >= 180 {
				lo -= 360
			}
			for _, i := range idx.cells[cell(lat+float64(dy), lo)] {
				c := idx.cities[i]
				if d := distanceKm(lat, lon, c.lat, c.lon); d < bestKm {
					best, bestKm = i, d
				}
			}
		}
	}
	if best < 0 || bestKm > regionKm {
		return Place{}, false
	}
	c := idx.cities[best]
	p := Place{Region: idx.regions[c.cc+"."+c.rc], Country: idx.countries[c.cc], CountryCode: c.cc}
	if bestKm <= cityKm {
		p.City = c.name
	}
	return p, true
}
