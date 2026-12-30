// Package fsutil holds small file operations that differ between systems.
package fsutil

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

const (
	replaceWait  = 2 * time.Second
	replacePause = 20 * time.Millisecond
)

// Replace renames from over to, for the state and config files of CloudFerry.
// While another program (a virus scanner, an indexer) holds one of the two, it
// tries again for up to 2 s; then it returns the error and both are unchanged.
func Replace(from, to string) error {
	deadline := time.Now().Add(replaceWait)
	for {
		err := os.Rename(from, to)
		if err == nil || !isHeld(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(replacePause)
	}
}

// isHeld reports the two errors a rename gets for a file that is open elsewhere:
// a sharing violation for the source, access denied for the target.
func isHeld(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
