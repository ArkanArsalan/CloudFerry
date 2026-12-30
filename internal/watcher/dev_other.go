//go:build !unix && !windows

package watcher

import "os"

// deviceOf is not available here: no directory is ever reported as being on a
// different device (decision D-019).
func deviceOf(string, os.FileInfo) (uint64, bool) { return 0, false }

// sameVolume compares two results of deviceOf.
func sameVolume(a, b uint64) bool { return a == b }
