//go:build windows

package main

import (
	"errors"
	"os"
	"strconv"
	"sync"

	"golang.org/x/sys/windows"
)

// lockByte is the byte a lock takes. It is far behind the text of the file, so
// that other processes can still read the holder's PID: on Windows a locked
// byte cannot be read.
const lockByte = 1 << 30

func lockFile(f *os.File, flags uint32) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), flags|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0,
		&windows.Overlapped{Offset: lockByte})
}

// tryFlock takes an exclusive, non-blocking lock on f. acquired=false with a
// nil error means somebody else holds it. The lock is released when f is
// closed or the process dies.
func tryFlock(f *os.File) (acquired bool, err error) {
	err = lockFile(f, windows.LOCKFILE_EXCLUSIVE_LOCK)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return err == nil, err
}

// isLocked reports whether somebody holds the lock of the file. It never keeps
// the lock: a missing file means not locked.
func isLocked(path string) (bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	err = lockFile(f, 0) // shared
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &windows.Overlapped{Offset: lockByte})
	return false, nil
}

// pidAlive reports whether a process with this PID runs (access denied counts
// as alive).
func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return !errors.Is(err, windows.ERROR_INVALID_PARAMETER) // no such process
	}
	defer windows.CloseHandle(h)
	ev, err := windows.WaitForSingleObject(h, 0)
	return err != nil || ev != windows.WAIT_OBJECT_0
}

// syncEvent is the name of the "sync now" event of the daemon with this PID.
func syncEvent(pid int) *uint16 {
	name, _ := windows.UTF16PtrFromString(`Local\CloudFerry-sync-` + strconv.Itoa(pid)) // no NUL in it
	return name
}

// signalSync asks the daemon with this exact PID to sync now.
func signalSync(pid int) error {
	event, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, syncEvent(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(event)
	return windows.SetEvent(event)
}

// ignoreSyncSignal does nothing: an event cannot end a process.
func ignoreSyncSignal() {}

// notifySync delivers "sync now" requests on the returned channel. If the
// events cannot be created nothing is delivered, and signalSync fails for the
// sender.
func notifySync() (<-chan os.Signal, func()) {
	ch := make(chan os.Signal, 4)
	// Resets itself. An error with a handle only says that the event existed.
	request, _ := windows.CreateEvent(nil, 0, 0, syncEvent(os.Getpid()))
	if request == 0 {
		return ch, func() {}
	}
	quit, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(request)
		return ch, func() {}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			ev, err := windows.WaitForMultipleObjects([]windows.Handle{request, quit}, false, windows.INFINITE)
			if err != nil || ev != windows.WAIT_OBJECT_0 {
				return
			}
			select {
			case ch <- os.Interrupt: // the value is not looked at
			default:
			}
		}
	}()
	return ch, sync.OnceFunc(func() {
		_ = windows.SetEvent(quit)
		<-done
		_ = windows.CloseHandle(request)
		_ = windows.CloseHandle(quit)
	})
}
