// Package buildinfo carries values set at build time with -ldflags.
package buildinfo

// Version is set with -ldflags "-X muncher/internal/buildinfo.Version=...".
var Version = "dev"

// Muncher's own provider keys, used where an admin has not added theirs.
// Release builds set them from the build environment (see the Makefile:
// MUNCHER_BUILD_TMDB_KEY and MUNCHER_BUILD_FANART_KEY), so they are never
// stored in the repository. Empty in a plain build: then only the admin's
// own keys are used.
var (
	TMDbKey   = ""
	FanartKey = ""
)
