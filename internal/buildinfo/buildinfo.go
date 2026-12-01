// Package buildinfo carries values set at build time with -ldflags.
package buildinfo

// Version is set with -ldflags "-X muncher/internal/buildinfo.Version=...".
var Version = "dev"
