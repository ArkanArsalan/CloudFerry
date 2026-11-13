//go:build unix

package rclonecmd

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// terminate asks the process to stop gracefully (D-019, D-028).
func terminate(p *os.Process) error { return p.Signal(syscall.SIGTERM) }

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
func pidCmdline(pid int) (cmdline string, ok bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return "", false
	}
	return strings.ReplaceAll(string(b), "\x00", " "), true
}
