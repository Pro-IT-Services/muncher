// Command fake-tmdb runs a small stand-in for the TMDb API with a fixed
// catalogue and generated artwork, for developing and demoing Muncher
// without a real API key. It is a development tool and is not shipped.
//
//	go run ./cmd/fake-tmdb -listen 127.0.0.1:8999
//	MUNCHER_TMDB_URL=http://127.0.0.1:8999/3 \
//	MUNCHER_TMDB_IMAGE_URL=http://127.0.0.1:8999/img \
//	MUNCHER_TMDB_KEY=dev ./bin/muncher
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"muncher/internal/metadata/tmdbfake"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8999", "address to listen on (keep it on localhost)")
	key := flag.String("key", "", `API key to require ("" accepts any)`)
	flag.Parse()
	fake := &tmdbfake.Server{Key: *key, ImageBase: "http://" + *listen + "/img"}
	srv := &http.Server{Addr: *listen, Handler: fake, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("fake TMDb on http://%s/3 (images under /img)", *listen)
	log.Fatal(srv.ListenAndServe())
}
