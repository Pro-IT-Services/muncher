package api

import (
	_ "embed"
	"net/http"
)

// openAPISpec is the API description. A test checks that every route in the
// code is documented here and every documented route exists.
//
//go:embed openapi.yaml
var openAPISpec []byte

func serveSpec(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(openAPISpec)
}
