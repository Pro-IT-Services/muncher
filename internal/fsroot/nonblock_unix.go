//go:build unix

package fsroot

import "syscall"

// openNonblock makes opening a named pipe return at once instead of waiting
// for a writer. Reads from regular files are not affected.
const openNonblock = syscall.O_NONBLOCK
