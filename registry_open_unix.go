//go:build unix

package rufuzzy

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

var errSkipNonRegularDir = errors.New("rufuzzy: skip directory entry")

// openRegularReadOnlyNoBlock opens path with O_NONBLOCK so a FIFO/named pipe never stalls open(2),
// verifies via f.Stat() on the opened descriptor that it is a regular file (following symlinks to
// regular files while skipping symlinks to directories), clears O_NONBLOCK, and returns the same *os.File
// for LoadIndexFile with zero TOCTOU window.
func openRegularReadOnlyNoBlock(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		_ = syscall.Close(fd)
		return nil, fmt.Errorf("%w: failed to wrap file descriptor", ErrInvalidIndex)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if info.IsDir() {
		_ = f.Close()
		return nil, errSkipNonRegularDir
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("%w: not a regular file", ErrInvalidIndex)
	}
	if err := syscall.SetNonblock(fd, false); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
