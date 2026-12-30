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
