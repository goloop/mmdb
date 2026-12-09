//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package mmdb

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestOpenFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipe.mmdb")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skip(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := Open(path)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrArgument) {
			t.Fatalf("Open(fifo) = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Open(fifo) blocked")
	}
}
