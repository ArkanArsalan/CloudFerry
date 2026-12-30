package fsutil

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// lockByte is the byte a lock takes. It is far behind the text of a file, so
// that other processes can still read it: on Windows a locked byte cannot be
// read.
const lockByte = 1 << 30

// TryLock takes a lock on f without waiting, exclusive or shared with other
// shared ones. acquired=false with a nil error means somebody else holds it.
// The lock ends with Unlock, or when the process dies.
func TryLock(f *os.File, exclusive bool) (acquired bool, err error) {
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	err = windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &windows.Overlapped{Offset: lockByte})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return err == nil, err
}

// Unlock releases the lock TryLock took on f.
func Unlock(f *os.File) error {
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &windows.Overlapped{Offset: lockByte})
}
