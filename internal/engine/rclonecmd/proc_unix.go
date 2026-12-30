//go:build unix

package rclonecmd

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// terminate asks the process to stop gracefully (D-019, D-028).
func terminate(p *os.Process) error { return p.Signal(syscall.SIGTERM) }

// StartStoppable starts cmd so that Stop can ask it to end.
func StartStoppable(cmd *exec.Cmd) error { return cmd.Start() }

// wasSignaled reports whether the process was killed by a signal.
func wasSignaled(ps *os.ProcessState) bool {
	ws, ok := ps.Sys().(syscall.WaitStatus)
	return ok && ws.Signaled()
}

// pidAlive reports whether a process with this PID exists (EPERM counts as alive).
func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// pidCmdline returns the command line of pid with arguments joined by spaces.
// ok is false when it cannot be read (no /proc, no permission): callers must
// then assume the process is whatever they were afraid of.
func pidCmdline(pid int, _ string) (cmdline string, ok bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return "", false
	}
	return strings.ReplaceAll(string(b), "\x00", " "), true
}

// startChild starts cmd so that the kernel sends it SIGTERM when this process
// dies, even by SIGKILL (Linux only; elsewhere the field is ignored by the
// build tags below). Without it a killed daemon leaves rclone running, and the
// restarted daemon then waits out rclone's bisync lock.
//
// SIGTERM, not SIGKILL: it is the same graceful stop the syncer uses on
// cancel (D-019, D-028). rclone stops its transfers and removes its lock; a
// bisync cut short this way is recovered by the next run through --resilient
// --recover (D-034). SIGKILL would leave a stale lock and half-written files.
//
// Pdeathsig fires when the OS thread that forked the child exits, not when
// the process does. The goroutine is therefore pinned to its thread across the
// start; the runtime only ends a thread when a goroutine exits while pinned
// to it, and this one is unpinned before it returns, so the thread lives as
// long as the process.
func startChild(cmd *exec.Cmd) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	setPdeathsig(cmd.SysProcAttr)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	return cmd.Start()
}
