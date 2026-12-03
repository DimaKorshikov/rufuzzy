//go:build !unix

package rufuzzy

import (
	"errors"
	"fmt"
	"os"
)

var errSkipNonRegularDir = errors.New("rufuzzy: skip directory entry")

func openRegularReadOnlyNoBlock(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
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
	return f, nil
}
