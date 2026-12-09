//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly)

package mmdb

import "os"

func loadFile(f *os.File, size int) ([]byte, func() error, error) {
	buf, err := readFile(f, size)
	return buf, nil, err
}
