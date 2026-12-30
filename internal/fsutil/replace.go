//go:build !windows

package fsutil

import (
	"errors"
	"os"
	"syscall"
)

// Replace renames from over to, for the state and config files of CloudFerry.
func Replace(from, to string) error { return os.Rename(from, to) }

// ReplaceReadOnly renames from over to although to is read-only. It calls check
// first and renames only if that returns nil.
func ReplaceReadOnly(from, to string, check func() error) error {
	if err := check(); err != nil {
		return err
	}
	return os.Rename(from, to)
}

// CrossDevice reports whether a rename failed because from and to are on two
// drives, so that the file has to be copied.
func CrossDevice(err error) bool { return errors.Is(err, syscall.EXDEV) }
