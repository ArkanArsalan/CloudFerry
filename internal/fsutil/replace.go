//go:build !windows

// Package fsutil holds small file operations that differ between systems.
package fsutil

import "os"

// Replace renames from over to.
func Replace(from, to string) error { return os.Rename(from, to) }
