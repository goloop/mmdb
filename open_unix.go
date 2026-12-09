//go:build unix

package mmdb

import "syscall"

// A FIFO substituted between Stat and Open must not wait for a writer.
const openFlags = syscall.O_NONBLOCK
