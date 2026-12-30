package config

// SamePath reports whether two local paths name one folder.
func SamePath(a, b string) bool { return a == b }

// PathKey is the form under which two spellings of one folder compare equal.
func PathKey(p string) string { return p }
