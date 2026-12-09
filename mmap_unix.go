//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package mmdb

import (
	"fmt"
	"os"
	"syscall"
)

// loadFile maps size bytes of f read-only.
func loadFile(f *os.File, size int) ([]byte, func() error, error) {
	b, err := syscall.Mmap(int(f.Fd()), 0, size, syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return nil, nil, fmt.Errorf("mmdb: map %s: %w", f.Name(), err)
	}
	return b, func() error { return syscall.Munmap(b) }, nil
}
