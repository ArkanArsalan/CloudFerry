package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	replaceWait  = 2 * time.Second
	replacePause = 20 * time.Millisecond
)

// Replace renames from over to, for the state and config files of CloudFerry.
// While another program (a virus scanner, an indexer) holds one of the two, it
// tries again for up to 2 s; then it returns the error and both are unchanged.
func Replace(from, to string) error {
	return WhileHeld(func() error { return os.Rename(from, to) })
}

// ReplaceReadOnly renames from over to although to is read-only. to stays
// read-only until it is replaced, so nothing can write to it in between. It
// needs Windows 10 1809 and NTFS; where that is missing it fails and both
// files are unchanged. Held files are waited for as in Replace. check is called
// before each attempt, as the files may change during the wait; its error ends
// the wait and is returned, and nothing is renamed.
func ReplaceReadOnly(from, to string, check func() error) error {
	return WhileHeld(func() error {
		if err := check(); err != nil {
			return err
		}
		if err := renameReadOnly(from, to); err != nil {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
		}
		return nil
	})
}

// WhileHeld runs op and, for as long as it fails because another program holds
// a file, again for up to 2 s.
func WhileHeld(op func() error) error {
	deadline := time.Now().Add(replaceWait)
	for {
		err := op()
		if err == nil || !isHeld(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(replacePause)
	}
}

// isHeld reports the two errors a rename gets for a file that is open elsewhere:
// a sharing violation for the source, access denied for the target.
func isHeld(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

// CrossDevice reports whether a rename failed because from and to are on two
// drives, so that the file has to be copied.
func CrossDevice(err error) bool { return errors.Is(err, windows.ERROR_NOT_SAME_DEVICE) }

// renameReadOnly is a rename that replaces a read-only target. MoveFileEx,
// which os.Rename uses, refuses one.
func renameReadOnly(from, to string) error {
	source, err := longPath(from)
	if err != nil {
		return err
	}
	target, err := longPath(to)
	if err != nil {
		return err
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(&source[0], windows.DELETE|windows.SYNCHRONIZE, share, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	// FILE_RENAME_INFO; the name follows the fixed part.
	type renameInfo struct {
		flags  uint32
		root   windows.Handle
		length uint32 // of the name, in bytes, without the NUL
		name   [1]uint16
	}
	size := int(unsafe.Offsetof(renameInfo{}.name)) + len(target)*2
	buf := make([]uint64, (size+7)/8) // aligned for the handle
	info := (*renameInfo)(unsafe.Pointer(&buf[0]))
	info.flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS |
		windows.FILE_RENAME_IGNORE_READONLY_ATTRIBUTE
	info.length = uint32((len(target) - 1) * 2)
	copy(unsafe.Slice(&info.name[0], len(target)), target)
	return windows.SetFileInformationByHandle(h, windows.FileRenameInfoEx, (*byte)(unsafe.Pointer(&buf[0])), uint32(size))
}

// longPath is path as UTF-16, in the form that allows more than MAX_PATH.
func longPath(path string) ([]uint16, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if len(filepath.VolumeName(abs)) == 2 { // a drive letter
		abs = `\\?\` + abs
	}
	return windows.UTF16FromString(abs)
}
