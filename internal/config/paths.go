package config

import "path/filepath"

// Local paths are compared through these, never as text: some systems do not
// tell capital letters apart. Remote paths are not local paths.

// PathKey is the form under which two spellings of one local path compare equal.
func PathKey(p string) string { return foldPath(filepath.Clean(p)) }

// SamePath reports whether two local paths name one folder.
func SamePath(a, b string) bool { return PathKey(a) == PathKey(b) }

// localWithin is within for local paths.
func localWithin(p, base string) bool {
	return within(foldPath(p), foldPath(base), string(filepath.Separator))
}

// isRoot reports whether a clean path is the root of a file system or drive.
func isRoot(p string) bool { return p == filepath.VolumeName(p)+string(filepath.Separator) }
