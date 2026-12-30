//go:build !unix && !windows

package watcher

import "os"

// deviceOf is not available here: no directory is ever reported as being on a
// different device (decision D-019).
func deviceOf(string, os.FileInfo) (uint64, bool) { return 0, false }

// sameVolume compares two results of deviceOf.
func sameVolume(a, b uint64) bool { return a == b }

// rootVolumeKnown accepts every root: a folder inside is only left out if the
// system says that it is on another device.
func rootVolumeKnown(uint64, bool) bool { return true }

// longPath is path as the system should read it, which here is as it is.
func longPath(path string) string { return path }
