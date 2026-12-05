//go:build !unix

package fsroot

// nonBlock: opening a file does not wait here (Windows has no named pipes in
// the file system to wait on).
const nonBlock = 0
