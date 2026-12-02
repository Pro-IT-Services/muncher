package api

import "testing"

// The compatible routes register without clashing.
func TestJellyfinRoutesRegister(t *testing.T) {
	(&jfServer{server: &server{}}).jfMux()
}
