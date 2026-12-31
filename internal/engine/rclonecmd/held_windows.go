package rclonecmd

import (
	"errors"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

func init() {
	if !engine.CaseBlind {
		return // switched on by the next commit
	}
	literalPath = windowsLiteralPath
	longName = windowsLongName
	nameCannotExist = func(err error) bool {
		return errors.Is(err, windows.ERROR_INVALID_NAME) || errors.Is(err, windows.ERROR_FILENAME_EXCED_RANGE)
	}
	fileInUse = windowsInUse
	// rclone writes the text of the system's error, as this process does (Go asks
	// Windows for English first, else the language of the system).
	for _, e := range []syscall.Errno{windows.ERROR_SHARING_VIOLATION, windows.ERROR_LOCK_VIOLATION, windows.ERROR_USER_MAPPED_FILE} {
		patterns = append(patterns, pattern{sig: sigInUse, text: strings.ToLower(strings.TrimRight(e.Error(), ". \r\n"))})
	}
}

// windowsLiteralPath is path as rclone opens it: taken as written, so that a
// name such as NUL or one that ends in a full stop is the file of that name.
func windowsLiteralPath(path string) string {
	switch {
	case strings.HasPrefix(path, `\\?\`) || !filepath.IsAbs(path):
		return path
	case strings.HasPrefix(path, `\\`):
		return `\\?\UNC\` + filepath.Clean(path)[2:]
	}
	return `\\?\` + filepath.Clean(path)
}

// windowsLongName is the name under which its folder lists the item that path
// opens, "" if that cannot be told.
func windowsLongName(path string) string {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	var data windows.Win32finddata
	h, err := windows.FindFirstFile(p, &data)
	if err != nil {
		return ""
	}
	_ = windows.FindClose(h)
	return windows.UTF16ToString(data.FileName[:])
}

// windowsInUse opens path the way a run would need it, sharing everything:
// only what another program does not share can refuse it.
func windowsInUse(path string, replace bool) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	access := uint32(windows.GENERIC_READ)
	if replace {
		access |= windows.DELETE
	}
	h, err := windows.CreateFile(p, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
	}
	_ = windows.CloseHandle(h)
	return false
}
