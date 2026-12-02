// Command fake-tmdb runs a small stand-in for the TMDb API with a fixed
// catalogue and generated artwork, for developing and demoing Muncher
// without a real API key. It is a development tool and is not shipped.
//
//	go run ./cmd/fake-tmdb -listen 127.0.0.1:8999
//	MUNCHER_TMDB_URL=http://127.0.0.1:8999/3 \
//	MUNCHER_TMDB_IMAGE_URL=http://127.0.0.1:8999/img \
//	MUNCHER_TMDB_KEY=dev ./bin/muncher
//
// It also stands in for OMDb (MUNCHER_OMDB_URL=http://127.0.0.1:8999/omdb)
// and fanart.tv (MUNCHER_FANART_URL=http://127.0.0.1:8999/fanart/v3), and,
// for MusicBrainz (MUNCHER_MUSICBRAINZ_URL=http://127.0.0.1:8999/mb/ws/2) and
// the Cover Art Archive (MUNCHER_COVERART_URL=http://127.0.0.1:8999/caa), for
// AniList (MUNCHER_ANILIST_URL=http://127.0.0.1:8999/anilist), and,
// for trying requests, for a Radarr (http://127.0.0.1:8999/radarr) and a
// Sonarr (http://127.0.0.1:8999/sonarr) whose API key is "dev".
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"muncher/internal/metadata/tmdbfake"
	"muncher/internal/requests/fulfil/arrfake"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8999", "address to listen on (keep it on localhost)")
	key := flag.String("key", "", `API key to require ("" accepts any)`)
	flag.Parse()
	fake := &tmdbfake.Server{Key: *key, ImageBase: "http://" + *listen + "/img"}
	mux := http.NewServeMux()
	mux.Handle("/radarr/", http.StripPrefix("/radarr", arrfake.New("radarr", "dev")))
	mux.Handle("/sonarr/", http.StripPrefix("/sonarr", arrfake.New("sonarr", "dev")))
	mux.Handle("/", fake)
	srv := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("fake TMDb on http://%s/3 (images under /img)", *listen)
	log.Fatal(srv.ListenAndServe())
}
