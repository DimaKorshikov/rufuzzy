//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package rufuzzy

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
)

func TestRegistryLoadDirRejectsFIFOWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "trap.rfz")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	reg := NewRegistry(DefaultRegistryOptions())
	loaded, err := reg.LoadDir(dir)
	if !errors.Is(err, ErrInvalidIndex) || len(loaded) != 0 {
		t.Fatalf("LoadDir(with FIFO) = (%+v, %v), want (empty, ErrInvalidIndex)", loaded, err)
	}
}
