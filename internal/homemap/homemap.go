// Package homemap maps between absolute paths and pair-relative paths for the
// home folders of a pair (D-046). A switched-on home folder ~/Documents is
// treated as mounted at the pair-relative path "Documents/", so the journal,
// the per-file status, the conflict handling and the trash all speak the same
// "<name>/rest" paths as for any other folder of the pair. It is pure path
// arithmetic: it never touches the disk.
package homemap

import (
	"path"
	"path/filepath"
	"strings"
)

// Mounts maps a home folder's name to its resolved absolute path. The zero
// value (nil) has no mounts.
type Mounts map[string]string

// Has reports whether name is a mounted home folder.
func (m Mounts) Has(name string) bool { _, ok := m[name]; return ok }

// Top returns the first element of the slash path rel.
func Top(rel string) string { top, _, _ := strings.Cut(rel, "/"); return top }

// Rel turns an absolute path inside a home folder into "<name>/rest" ("<name>"
// for the folder itself). ok is false for any other path, including the rest
// of ~ outside the mounted folders.
func (m Mounts) Rel(abs string) (rel string, ok bool) {
	abs = filepath.Clean(abs)
	for name, home := range m {
		r, err := filepath.Rel(home, abs)
		if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			continue
		}
		if r == "." {
			return name, true
		}
		return name + "/" + filepath.ToSlash(r), true
	}
	return "", false
}

// Abs is the inverse of Rel. ok is false when the first element of rel is not
// a mounted folder or rel would leave it.
func (m Mounts) Abs(rel string) (abs string, ok bool) {
	name, rest, _ := strings.Cut(rel, "/")
	home, ok := m[name]
	if !ok {
		return "", false
	}
	if rest == "" {
		return home, true
	}
	if path.Clean(rest) != rest || !filepath.IsLocal(filepath.FromSlash(rest)) {
		return "", false
	}
	return filepath.Join(home, filepath.FromSlash(rest)), true
}
