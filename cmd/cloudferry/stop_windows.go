package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// stopWait is how long "service stop" waits: longer than rclone takes to stop
// (31 s; rclonecmd.DefaultStopTimeout is 35 s).
const stopWait = 60 * time.Second

// daemonMark names the lock the daemon holds from its start to its end, so
// that it is found before its API answers. No pair name has a "+".
const daemonMark = "+daemon"

// stopEvent is the name of the "stop" event of the daemon with this PID.
func stopEvent(pid int) *uint16 {
	name, _ := windows.UTF16PtrFromString(`Local\CloudFerry-stop-` + strconv.Itoa(pid)) // no NUL in it
	return name
}

// stopContext also ends ctx when "cloudferry service stop" asks, which then
// does what SIGTERM does on Linux. If the events cannot be created nothing
// ends it, and the sender is told that it cannot reach the daemon.
func stopContext(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	// Stays set, so a request during the start is not lost.
	request, err := windows.CreateEvent(nil, 1, 0, stopEvent(os.Getpid()))
	if request == 0 {
		slog.Warn(`"cloudferry service stop" cannot stop this CloudFerry: its event cannot be created`, "error", err.Error())
		return ctx, cancel
	}
	quit, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(request)
		slog.Warn(`"cloudferry service stop" cannot stop this CloudFerry: its event cannot be created`, "error", err.Error())
		return ctx, cancel
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ev, err := windows.WaitForMultipleObjects([]windows.Handle{request, quit}, false, windows.INFINITE)
		if err == nil && ev == windows.WAIT_OBJECT_0 {
			cancel()
		}
	}()
	return ctx, func() {
		cancel()
		_ = windows.SetEvent(quit)
		<-done
		_ = windows.CloseHandle(request)
		_ = windows.CloseHandle(quit)
	}
}

// markDaemon takes the daemon's lock. The error is that another daemon holds
// it: this one must then end before it takes a pair lock, which would make the
// other skip that pair.
func markDaemon(runtimeDir string) (release func(), err error) {
	for range 20 { // "service stop" looks at the lock for a moment
		var l *pairLock
		if l, err = lockPair(runtimeDir, daemonMark, "run"); err == nil {
			return l.Release, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	var held *lockedError
	if errors.As(err, &held) {
		return nil, errors.New("CloudFerry is already running; this second daemon ends")
	}
	slog.Warn(`"cloudferry service stop" may not find this CloudFerry while it starts: its lock cannot be taken`, "error", err.Error())
	return func() {}, nil
}

// daemonPID is the PID of the running daemon, 0 if none runs: its API says it,
// else its lock does.
func daemonPID(runtimeDir string) (int, error) {
	client := &api.Client{SocketPath: api.SocketPath(runtimeDir)}
	path := lockPath(runtimeDir, daemonMark)
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if h, err := client.Health(); err == nil && h.PID > 0 {
			return h.PID, nil
		}
		locked, err := isLocked(path)
		if err != nil || !locked {
			return 0, err
		}
		if pid := readLockPID(path); pid > 0 {
			return pid, nil
		}
		if time.Now().After(end) { // locked, but the PID is not written
			return 0, fmt.Errorf("CloudFerry is running but its PID cannot be read from %s", path)
		}
	}
}

// stopProcess asks the daemon with this PID to stop and waits until its process
// has ended.
func stopProcess(pid int, wait time.Duration) error {
	// Held open to the end, so that the PID cannot go to another process.
	p, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil // no such process any more
	}
	if err != nil {
		return fmt.Errorf("cannot reach CloudFerry (PID %d): %w", pid, err)
	}
	defer windows.CloseHandle(p)
	ended := func(d time.Duration) bool {
		r, err := windows.WaitForSingleObject(p, uint32(d.Milliseconds()))
		return err == nil && r == windows.WAIT_OBJECT_0
	}
	event, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, stopEvent(pid))
	if err == nil {
		defer windows.CloseHandle(event)
		err = windows.SetEvent(event)
	}
	if err != nil {
		if ended(0) {
			return nil
		}
		return fmt.Errorf("cannot ask CloudFerry (PID %d) to stop; it may run in another Windows session: %w", pid, err)
	}
	if !ended(wait) {
		return fmt.Errorf("CloudFerry (PID %d) did not stop within %v", pid, wait)
	}
	return nil
}

// keepUninstalled saves start at sign-in as off. Without a saved choice it
// counts as on, and the next start of the daemon would write the entry again.
func keepUninstalled() error {
	env, _, err := platformEnv()
	if err != nil {
		return err
	}
	return saveStartup(filepath.Join(env.Dirs.State, startupFile), false)
}

// systemService runs the "service" commands that only Windows has.
func systemService(args []string, stdout, stderr io.Writer) (code int, done bool) {
	if args[0] != "stop" {
		return 0, false
	}
	if code, done := parseNoArgs("service stop", args[1:], stdout, stderr); done {
		return code, true
	}
	pid, err := runningDaemon()
	if err == nil && pid > 0 {
		err = stopProcess(pid, stopWait)
	}
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "cloudferry service stop: %v\n", err)
		return 1, true
	case pid == 0:
		fmt.Fprintln(stdout, "CloudFerry is not running.")
	default:
		fmt.Fprintln(stdout, "CloudFerry has stopped.")
	}
	return 0, true
}

func runningDaemon() (int, error) {
	env, _, err := platformEnv()
	if err != nil {
		return 0, err
	}
	return daemonPID(env.Dirs.Runtime)
}

// serviceRunning adds to "service status" whether the daemon runs.
func serviceRunning(stdout io.Writer) {
	switch pid, err := runningDaemon(); {
	case err != nil:
		fmt.Fprintf(stdout, "running: unknown (%v)\n", err)
	case pid == 0:
		fmt.Fprintln(stdout, "running: no")
	default:
		fmt.Fprintf(stdout, "running: yes (PID %d)\n", pid)
	}
}
