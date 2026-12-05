//go:build !unix

package fsroot

// openNonblock: opening a file does not wait here.
const openNonblock = 0
