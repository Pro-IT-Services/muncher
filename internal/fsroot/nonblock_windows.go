//go:build windows

package fsroot

// nonBlock: Windows has no named pipes in the file system to wait on.
const nonBlock = 0
