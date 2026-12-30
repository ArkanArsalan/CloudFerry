package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// pairLock is the per-pair lock (D-031): flock on <runtime>/<pair>.lock with
// the holder's PID written into the file. Only one CloudFerry process at a
// time may work on a pair (invariant I5).
type pairLock struct{ f *os.File }

// lockedError: another process holds the pair's lock. PID is 0 if unknown.
type lockedError struct {
	Pair string
	PID  int
	Role string // "run", "sync" or "link"; "" if unknown
}

func (e *lockedError) Error() string {
	if e.PID > 0 {
		return fmt.Sprintf("another CloudFerry process (PID %d) is using pair %s", e.PID, e.Pair)
	}
	return fmt.Sprintf("another CloudFerry process is using pair %s", e.Pair)
}

func lockPath(runtimeDir, pair string) string { return filepath.Join(runtimeDir, pair+".lock") }

// lockPair takes the pair's lock without waiting. If it is held, the error is
// a *lockedError. The runtime directory is created 0700.
func lockPair(runtimeDir, pair, role string) (*pairLock, error) {
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return nil, err
	}
	path := lockPath(runtimeDir, pair)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	ok, err := tryFlock(f)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	if !ok {
		f.Close()
		pid, r := readLockInfo(path)
		return nil, &lockedError{Pair: pair, PID: pid, Role: r}
	}
	if err := f.Truncate(0); err == nil {
		_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+" "+role+"\n"), 0)
	}
	return &pairLock{f: f}, nil
}

// Release empties the PID (so status does not report a finished process) and
// releases the lock.
func (l *pairLock) Release() {
	if l == nil || l.f == nil {
		return
	}
	_ = l.f.Truncate(0)
	unlockFlock(l.f)
	_ = l.f.Close()
	l.f = nil
}

// readLockInfo returns the PID and role in a lock file ("PID role"; an old
// file with only the PID gives role ""). PID 0 means unknown.
func readLockInfo(path string) (int, string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, ""
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, ""
	}
	pid, err := strconv.Atoi(f[0])
	if err != nil || pid <= 0 {
		return 0, ""
	}
	if len(f) > 1 {
		return pid, f[1]
	}
	return pid, ""
}

// readLockPID returns the PID in a lock file, or 0.
func readLockPID(path string) int {
	pid, _ := readLockInfo(path)
	return pid
}
