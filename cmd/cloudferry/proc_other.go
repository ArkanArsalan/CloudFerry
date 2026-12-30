//go:build !(unix && !solaris && !illumos && !aix) && !windows

package main

import (
	"errors"
	"os"
)

var errNoProc = errors.New("not supported on this OS yet")

func tryFlock(*os.File) (bool, error) { return false, errNoProc }
func unlockFlock(*os.File)            {}
func isLocked(string) (bool, error)   { return false, errNoProc }
func pidAlive(int) bool               { return false }
func signalSync(int) error            { return errNoProc }
func ignoreSyncSignal()               {}
func notifySync() (<-chan os.Signal, func()) {
	return make(chan os.Signal), func() {}
}
