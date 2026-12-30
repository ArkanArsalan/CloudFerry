//go:build !windows

package watcher

import "github.com/fsnotify/fsnotify"

// recursive is false: fsnotify watches one directory at a time, and only those
// that were added.
const recursive = false

func newSource(bool) (source, <-chan fsnotify.Event, <-chan error, error) {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, nil, nil, err
	}
	return fsw, fsw.Events, fsw.Errors, nil
}
