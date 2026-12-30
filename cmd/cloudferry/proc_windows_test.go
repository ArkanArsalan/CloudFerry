package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestWindowsLockHolder is the other process of TestWindowsLockTwoProcesses;
// without CF_LOCK_DIR it does nothing.
func TestWindowsLockHolder(t *testing.T) {
	dir := os.Getenv("CF_LOCK_DIR")
	if dir == "" {
		return
	}
	if _, err := lockPair(dir, "p", "run"); err != nil {
		t.Fatal(err)
	}
	fmt.Println("locked")
	time.Sleep(time.Minute)
}

// One process at a time works on a pair (I5), the others can read who holds
// it, and the lock of a killed process is free again.
func TestWindowsLockTwoProcesses(t *testing.T) {
	dir := t.TempDir()
	path := lockPath(dir, "p")
	if locked, err := isLocked(path); locked || err != nil {
		t.Fatalf("no lock file: locked=%v err=%v", locked, err)
	}
	holder := exec.Command(os.Args[0], "-test.run=^TestWindowsLockHolder$")
	holder.Env = append(os.Environ(), "CF_LOCK_DIR="+dir)
	out, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	stop := func() { _ = holder.Process.Kill(); _ = holder.Wait() }
	t.Cleanup(stop)
	if line, _ := bufio.NewReader(out).ReadString('\n'); strings.TrimSpace(line) != "locked" {
		t.Fatalf("helper said %q", line)
	}

	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if ok, err := tryFlock(f); ok || err != nil {
		t.Fatalf("second tryFlock = %v, %v", ok, err)
	}
	if locked, err := isLocked(path); !locked || err != nil {
		t.Fatalf("isLocked = %v, %v", locked, err)
	}
	if pid, role := readLockInfo(path); pid != holder.Process.Pid || role != "run" {
		t.Fatalf("lock text: %d %q, want %d run", pid, role, holder.Process.Pid)
	}
	var held *lockedError
	if _, err := lockPair(dir, "p", "sync"); !errors.As(err, &held) || held.PID != holder.Process.Pid {
		t.Fatalf("lockPair while held: %v", err)
	}

	stop()
	start := time.Now()
	var l *pairLock
	for l == nil {
		if l, err = lockPair(dir, "p", "sync"); err != nil {
			if time.Since(start) > 2*time.Second {
				t.Fatal("still locked 2 s after the holder was killed: ", err)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	t.Logf("lock free %v after the holder ended", time.Since(start))
	if locked, err := isLocked(path); !locked || err != nil {
		t.Fatalf("isLocked of our own lock = %v, %v", locked, err)
	}
	if pid := readLockPID(path); pid != os.Getpid() {
		t.Fatalf("PID while held = %d", pid)
	}
	l.Release()
	if locked, err := isLocked(path); locked || err != nil {
		t.Fatalf("after Release: locked=%v err=%v", locked, err)
	}
	if ok, err := tryFlock(f); !ok || err != nil {
		t.Fatalf("after Release and isLocked: tryFlock = %v, %v", ok, err)
	}
}

func TestWindowsPidAlive(t *testing.T) {
	gone := exec.Command("cmd", "/c", "exit 0")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	if !pidAlive(os.Getpid()) || pidAlive(gone.Process.Pid) || pidAlive(0) || pidAlive(-1) {
		t.Fatal("pidAlive is wrong")
	}
}

func TestWindowsSyncNow(t *testing.T) {
	if err := signalSync(os.Getpid()); err == nil {
		t.Fatal("sync request without a daemon succeeded")
	}
	requests, stop := notifySync()
	defer stop()
	ignoreSyncSignal()
	for range 2 {
		if err := signalSync(os.Getpid()); err != nil {
			t.Fatal(err)
		}
		select {
		case <-requests:
		case <-time.After(5 * time.Second):
			t.Fatal("request not delivered")
		}
	}
	select {
	case <-requests:
		t.Fatal("one request delivered twice")
	case <-time.After(200 * time.Millisecond):
	}
	stop()
	if err := signalSync(os.Getpid()); err == nil {
		t.Fatal("sync request after stop succeeded")
	}
}
