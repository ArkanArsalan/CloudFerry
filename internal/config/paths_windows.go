package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// LongPath is p with the short 8.3 names Windows may use in it written out, so
// that two spellings of one folder compare equal. The part of p that does not
// exist, or cannot be read, stays as it is.
func LongPath(p string) string {
	rest := ""
	for current := p; ; {
		if long, err := longName(current); err == nil {
			return filepath.Join(long, rest)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return p
		}
		rest = filepath.Join(filepath.Base(current), rest)
		current = parent
	}
}

func longName(p string) (string, error) {
	in, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return "", err
	}
	out := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(in, &out[0], uint32(len(out)))
	if err != nil {
		return "", err
	}
	return windows.UTF16ToString(out[:n]), nil
}

// foldPath ignores capital letters, as NTFS does by default.
func foldPath(p string) string { return strings.ToUpper(p) }

// checkPathForm refuses a clean absolute path that the folder rules cannot
// judge by its text: one that is not on a drive letter, or one that Windows
// opens as another folder than it names (a name ending in a dot or space, or a
// stream suffix).
func checkPathForm(p string) error {
	drive := filepath.VolumeName(p)
	if len(drive) != 2 || drive[1] != ':' {
		return errors.New(`must be on a drive letter, like C:\Users\you\Documents: network shares and \\?\ or \\.\ paths cannot be synced`)
	}
	for _, name := range strings.Split(p[len(drive):], `\`) {
		if strings.ContainsRune(name, ':') || name != strings.TrimRight(name, " .") {
			return fmt.Errorf("Windows reads %q as another name of a folder: a name must not contain a colon or end in a dot or space", name)
		}
	}
	return nil
}
