package fsutil

import (
	"path/filepath"
	"strings"
)

// GlobEscape makes the path p match itself in a filepath.Glob pattern. Windows
// has no escape character there, so each special character is put in a class of
// its own.
func GlobEscape(p string) string {
	if filepath.Separator != '\\' {
		p = strings.ReplaceAll(p, `\`, `\\`)
	}
	return strings.NewReplacer(`[`, `[[]`, `*`, `[*]`, `?`, `[?]`).Replace(p)
}
