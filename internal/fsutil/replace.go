//go:build !windows

// Package fsutil holds small file operations that differ between systems.
package fsutil

import "os"

// Replace renames from over to, for the state and config files of CloudFerry.
func Replace(from, to string) error { return os.Rename(from, to) }
