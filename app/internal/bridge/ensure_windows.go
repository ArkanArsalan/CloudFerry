package bridge

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/api"
)

const (
	daemonExe = "cloudferry.exe"
	daemonLog = "daemon.log"
	maxLog    = 5 << 20
)

// DaemonOptions is what EnsureDaemon needs from the app.
type DaemonOptions struct {
	Dir        string      // the app's own folder, the only place the daemon is started from
	LogDir     string      // where the daemon's messages go
	Installing func() bool // an update replaces the programs
	Report     func(message string)
}

// EnsureDaemon keeps the background program running while the app runs: it
// takes the one that already runs, else starts its own, and starts it again
// after an unexpected end (see Supervisor). It returns when there is nothing
// left to do; it never ends a daemon.
func EnsureDaemon(ctx context.Context, s *Service, o DaemonOptions) {
	runtimeDir := ""
	if s.client.SocketPath != "" {
		runtimeDir = filepath.Dir(s.client.SocketPath)
	}
	report := func(m string) {
		if m == keepsStopping || m == noAnswer {
			m += "\n\nIts log is " + filepath.Join(o.LogDir, daemonLog)
		}
		log.Print(m)
		o.Report(m)
	}
	f := newFinder(s.client, runtimeDir, oneAtATime(report))
	(&Supervisor{
		Find:       func() (Daemon, bool) { return f.find(ctx) },
		Start:      o.start(),
		Installing: o.Installing,
		Report:     report,
		now:        time.Now,
		poll:       time.Second,
		retry:      retryAfter,
	}).Run(ctx)
}

// start is Supervisor.Start.
func (o DaemonOptions) start() func() (Daemon, error) {
	return unlessInterrupted(o.Dir, func() (Daemon, error) { return startDaemon(o.Dir, o.LogDir) })
}

// child is a daemon this app started.
type child struct{ cmd *exec.Cmd }

func (c *child) Wait() int {
	if err := c.cmd.Wait(); c.cmd.ProcessState == nil {
		log.Printf("wait for the daemon: %v", err)
		return -1
	}
	return c.cmd.ProcessState.ExitCode()
}

// startDaemon runs "cloudferry.exe run" from dir, never from PATH or the
// current folder. CREATE_NO_WINDOW gives it a console that nobody sees, which
// rclone shares: that is how it can be asked to stop. It is in no job of the
// app, so it stays when the app ends.
func startDaemon(dir, logDir string) (Daemon, error) {
	exe := filepath.Join(dir, daemonExe)
	if fi, err := os.Stat(exe); !filepath.IsAbs(exe) || err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is missing from %s. Install CloudFerry again.", daemonExe, dir)
	}
	cmd := exec.Command(exe, "run")
	cmd.Dir = dir // not the current folder, which the daemon would keep in use
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := OpenLog(logDir, daemonLog)
	if err != nil {
		log.Printf("the daemon's messages are lost: %v", err)
	} else {
		defer out.Close() // the daemon has its own handle
		cmd.Stdout, cmd.Stderr = out, out
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s does not start: %w", exe, err)
	}
	return &child{cmd}, nil
}

// other is a daemon somebody else started.
type other struct{ process windows.Handle }

func (o *other) Wait() int {
	defer windows.CloseHandle(o.process)
	var code uint32
	_, err := windows.WaitForSingleObject(o.process, windows.INFINITE)
	if err == nil {
		err = windows.GetExitCodeProcess(o.process, &code)
	}
	if err != nil {
		log.Printf("wait for the daemon: %v", err)
		return -1
	}
	return int(code)
}

// findDaemon returns the daemon that already runs (see finder).
func findDaemon(ctx context.Context, client *api.Client, runtimeDir string, report func(string)) (Daemon, bool) {
	return newFinder(client, runtimeDir, report).find(ctx)
}

func newFinder(client *api.Client, runtimeDir string, report func(string)) *finder {
	return &finder{
		health: func() (int, bool) {
			h, err := client.Health()
			return h.PID, err == nil && h.PID > 0
		},
		watch:  watchDaemon,
		locked: func() (bool, error) { return daemonLocked(runtimeDir) },
		report: report,
		now:    time.Now,
		poll:   200 * time.Millisecond,
		retry:  retryAfter,
	}
}

func watchDaemon(pid int) (Daemon, error) {
	p, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil, errGone // no such process any more
	}
	if err != nil {
		return nil, err
	}
	return &other{p}, nil
}

// daemonLocked reports whether a daemon holds its lock, which it does from its
// first moment to its end. Only a lock file that does not exist means that none
// does: what cannot be looked at is an error, never "free". The file's name is
// daemonMark in cmd/cloudferry and the locked byte that of internal/fsutil:
// keep them in sync.
func daemonLocked(runtimeDir string) (bool, error) {
	if !filepath.IsAbs(runtimeDir) {
		return false, fmt.Errorf("the folder of its lock is not known (%q)", runtimeDir)
	}
	f, err := os.Open(filepath.Join(runtimeDir, "+daemon.lock"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	at := &windows.Overlapped{Offset: 1 << 30}
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, at)
	switch {
	case err == nil:
		_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, at)
		return false, nil
	case errors.Is(err, windows.ERROR_LOCK_VIOLATION):
		return true, nil
	}
	return false, fmt.Errorf("lock %s: %w", f.Name(), err)
}

// OpenLog opens the log file name in dir to append to it. A large one is set
// aside first, so that there are at most two.
func OpenLog(dir, name string) (*os.File, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("no folder for %s", name)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, name)
	if fi, err := os.Stat(path); err == nil && fi.Size() > maxLog {
		_ = os.Rename(path, path+".old") // in use: appended to once more
	}
	return os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
}
