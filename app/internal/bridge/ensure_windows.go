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
	(&Supervisor{
		Find:       func() (Daemon, bool) { return findDaemon(ctx, s.client, runtimeDir) },
		Start:      func() (Daemon, error) { return startDaemon(o.Dir, o.LogDir) },
		Installing: o.Installing,
		Report: func(m string) {
			if m == keepsStopping {
				m += "\n\nIts log is " + filepath.Join(o.LogDir, daemonLog)
			}
			log.Print(m)
			o.Report(m)
		},
		now:  time.Now,
		poll: time.Second,
	}).Run(ctx)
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

// findDaemon returns the daemon that already runs. While one starts or stops
// (it holds its lock and does not answer) findDaemon waits, so that there are
// never two.
func findDaemon(ctx context.Context, client *api.Client, runtimeDir string) (Daemon, bool) {
	for ctx.Err() == nil {
		if h, err := client.Health(); err == nil && h.PID > 0 {
			p, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(h.PID))
			switch {
			case err == nil:
				return &other{p}, true
			case !errors.Is(err, windows.ERROR_INVALID_PARAMETER): // it runs, but is not ours to watch
				log.Printf("cannot watch the daemon (PID %d): %v", h.PID, err)
				return nil, true
			}
		} else if !daemonLocked(runtimeDir) {
			return nil, false
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil, true // the app ends: start nothing
}

// daemonLocked reports whether a daemon holds its lock, which it does from its
// first moment to its end. The file's name is daemonMark in cmd/cloudferry and
// the locked byte that of internal/fsutil: keep them in sync.
func daemonLocked(runtimeDir string) bool {
	if !filepath.IsAbs(runtimeDir) {
		return false
	}
	f, err := os.Open(filepath.Join(runtimeDir, "+daemon.lock"))
	if err != nil {
		return false
	}
	defer f.Close()
	at := &windows.Overlapped{Offset: 1 << 30}
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, at)
	if err == nil {
		_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, at)
	}
	return errors.Is(err, windows.ERROR_LOCK_VIOLATION)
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
