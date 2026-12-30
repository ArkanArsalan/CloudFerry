package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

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
