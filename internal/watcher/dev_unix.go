//go:build unix

package watcher

import (
	"os"
	"syscall"
)

// deviceOf returns the device number of the file system holding fi.
func deviceOf(_ string, fi os.FileInfo) (uint64, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true //nolint:unconvert // Dev is int32 on some platforms
}

// sameVolume compares two results of deviceOf.
func sameVolume(a, b uint64) bool { return a == b }

// rootVolumeKnown accepts every root: a folder inside is only left out if the
// system says that it is on another device.
func rootVolumeKnown(uint64, bool) bool { return true }

// longPath is path as the system should read it, which here is as it is.
func longPath(path string) string { return path }
