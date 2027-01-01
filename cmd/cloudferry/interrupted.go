package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// mayRun says why nothing may be synced, nil if it may: "run", "sync" and "link"
// ask it before they touch rclone or a pair. Every other command that moves
// files asks the daemon to do it. Only Windows has a reason
// (platform_windows.go).
var mayRun = func() error { return nil }

// refuseCutOff refuses while the programs in dir may be of two versions: the
// Windows setup keeps update.pending there while it replaces them
// (packaging/windows/cloudferry.iss, and app/internal/update reads it too).
func refuseCutOff(dir string) error {
	if _, err := os.Stat(filepath.Join(dir, "update.pending")); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return errors.New("the last update of CloudFerry was interrupted, so syncing is stopped until the setup has run again. " +
		"Download CloudFerry from https://github.com/ArkanArsalan/CloudFerry/releases and run the setup")
}
