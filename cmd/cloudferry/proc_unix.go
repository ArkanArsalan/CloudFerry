//go:build unix && !solaris && !illumos && !aix

package main

import (
	"errors"
	"os"
	"os/signal"
	"syscall"
)

// tryFlock takes an exclusive, non-blocking flock on f. acquired=false with
// a nil error means somebody else holds it. The lock is released when f is
// closed or the process dies.
func tryFlock(f *os.File) (acquired bool, err error) {
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return false, nil
		}
		return err == nil, err
	}
}

// unlockFlock does nothing: closing the file releases a flock.
func unlockFlock(*os.File) {}

// isLocked reports whether somebody holds the lock file's flock. It never
// takes the lock: a missing file means not locked.
func isLocked(path string) (bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		return false, nil
	}
}

// pidAlive reports whether a process with this PID exists.
func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// signalSync asks the daemon with this exact PID to sync now.
func signalSync(pid int) error { return syscall.Kill(pid, syscall.SIGUSR1) }

// ignoreSyncSignal makes this process survive a "sync now" signal meant for a
// daemon (the default action of SIGUSR1 is to terminate). Every lock holder
// calls it before taking a lock.
func ignoreSyncSignal() { signal.Ignore(syscall.SIGUSR1) }

// notifySync delivers "sync now" requests on the returned channel.
func notifySync() (<-chan os.Signal, func()) {
	ch := make(chan os.Signal, 4)
	signal.Notify(ch, syscall.SIGUSR1)
	return ch, func() { signal.Stop(ch) }
}
