// Command gen-places builds internal/places/places.tsv.gz, the offline
// city list used to name the places where photos were taken, from three
// GeoNames files (https://download.geonames.org/export/dump/, CC BY 4.0):
// cities15000.zip, countryInfo.txt and admin1CodesASCII.txt.
//
//	go run ./scripts/gen-places -dir /path/to/geonames -out internal/places/places.tsv.gz
//
// The output has three kinds of tab-separated lines:
//
//	C <country code> <country name>
//	R <country code>.<region code> <region name>
//	P <latitude> <longitude> <city> <country code> <region code>
package main

import (
	"archive/zip"
	"bufio"
	"compress/gzip"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

func main() {
	dir := flag.String("dir", ".", "folder with the GeoNames files")
	out := flag.String("out", "internal/places/places.tsv.gz", "file to write")
	flag.Parse()

	var lines []string
	countries, err := os.Open(filepath.Join(*dir, "countryInfo.txt"))
	if err != nil {
		log.Fatal(err)
	}
	sc := bufio.NewScanner(countries)
	for sc.Scan() {
		l := sc.Text()
		if strings.HasPrefix(l, "#") || l == "" {
			continue
		}
		f := strings.Split(l, "\t")
		if len(f) > 4 && len(f[0]) == 2 {
			lines = append(lines, "C\t"+f[0]+"\t"+clean(f[4]))
		}
	}
	countries.Close()

	regions, err := os.Open(filepath.Join(*dir, "admin1CodesASCII.txt"))
	if err != nil {
		log.Fatal(err)
	}
	sc = bufio.NewScanner(regions)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) > 1 && strings.Contains(f[0], ".") {
			lines = append(lines, "R\t"+f[0]+"\t"+clean(f[1]))
		}
	}
	regions.Close()

	zr, err := zip.OpenReader(filepath.Join(*dir, "cities15000.zip"))
	if err != nil {
		log.Fatal(err)
	}
	var cities []string
	for _, zf := range zr.File {
		if zf.Name != "cities15000.txt" {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			log.Fatal(err)
		}
		sc := bufio.NewScanner(io.LimitReader(rc, 64<<20))
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			f := strings.Split(sc.Text(), "\t")
			if len(f) < 11 {
				continue
			}
			// Districts ("Times Square") and historical, abandoned or
			// destroyed places are not where people say a photo was taken.
			switch f[7] {
			case "PPLX", "PPLH", "PPLQ", "PPLW", "PPLCH":
				continue
			}
			lat, err1 := strconv.ParseFloat(f[4], 64)
			lon, err2 := strconv.ParseFloat(f[5], 64)
			if err1 != nil || err2 != nil {
				continue
			}
			cities = append(cities, fmt.Sprintf("P\t%.4f\t%.4f\t%s\t%s\t%s", lat, lon, clean(f[1]), f[8], f[10]))
		}
		rc.Close()
	}
	zr.Close()
	if len(cities) == 0 {
		log.Fatal("no cities found")
	}
	sort.Strings(cities)
	lines = append(lines, cities...)

	w, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	gz, _ := gzip.NewWriterLevel(w, gzip.BestCompression)
	gz.Header.Name = "places.tsv"
	gz.Header.Comment = "From GeoNames (https://www.geonames.org/), CC BY 4.0"
	for _, l := range lines {
		io.WriteString(gz, l+"\n")
	}
	if err := gz.Close(); err != nil {
		log.Fatal(err)
	}
	w.Close()
	log.Printf("%d cities written to %s", len(cities), *out)
}

func clean(s string) string { return strings.Join(strings.Fields(strings.ReplaceAll(s, "\t", " ")), " ") }
