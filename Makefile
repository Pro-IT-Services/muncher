# Muncher build tasks. Run from the repository root inside the dev WSL distro.

VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
# Muncher's own TMDb and fanart.tv keys go into release builds from the build
# environment (a CI secret), never from the repository. Unset: no built-in keys.
LDFLAGS     := -s -w -X muncher/internal/buildinfo.Version=$(VERSION)                -X muncher/internal/buildinfo.TMDbKey=$(MUNCHER_BUILD_TMDB_KEY)                -X muncher/internal/buildinfo.FanartKey=$(MUNCHER_BUILD_FANART_KEY)
PG_TEST_DSN ?= $(or $(MUNCHER_TEST_PG_DSN),host=/var/run/postgresql dbname=postgres)
DATA_DIR    ?= .data

.PHONY: all check build build-go web generate generate-check test vet vuln audit run dev-api dev-web cross package clean

all: check build

## check: everything CI runs (vet, tests on both databases, vulnerability scans, generated code up to date)
check: generate-check vet test vuln audit

## generate: regenerate query code from SQL
generate:
	sqlc generate

generate-check:
	sqlc diff

vet:
	go vet ./...

## test: all tests on SQLite and PostgreSQL, with the race detector
test:
	MUNCHER_TEST_PG_DSN="$(PG_TEST_DSN)" go test -race ./...

vuln:
	govulncheck ./...

audit:
	cd web && npm audit

## web: build the frontend and embed it
web:
	cd web && npm ci && npm run build
	rm -rf internal/webui/dist
	cp -r web/dist internal/webui/dist
	touch internal/webui/dist/.keep

## build: frontend plus server binary in bin/
build: web build-go

build-go:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/muncher ./cmd/muncher

## run: build and start a dev server with its data in ./.data
run: build
	./bin/muncher --data-dir $(DATA_DIR)

## dev-api / dev-web: run the API and the Vite dev server (hot reload) in two terminals
dev-api:
	go run ./cmd/muncher --data-dir $(DATA_DIR) --debug

dev-web:
	cd web && npm run dev -- --host 0.0.0.0

## cross: release binaries for the main platforms (frontend must be built first)
cross:
	GOOS=linux   GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/muncher-linux-amd64 ./cmd/muncher
	GOOS=linux   GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/muncher-linux-arm64 ./cmd/muncher
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/muncher-windows-amd64.exe ./cmd/muncher
	GOOS=darwin  GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/muncher-darwin-arm64 ./cmd/muncher

## package: release downloads with Muncher's FFmpeg build bundled (dist/*.tar.xz, dist/*.zip; run make web and make cross first)
package:
	scripts/package.sh

clean:
	rm -rf bin dist web/dist
	find internal/webui/dist -mindepth 1 ! -name .keep -delete
