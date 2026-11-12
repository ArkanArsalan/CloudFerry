//go:build unix

package rclonecmd

import (
	"os"
	"syscall"
)

// terminate asks the process to stop gracefully (D-019, D-028).
func terminate(p *os.Process) error { return p.Signal(syscall.SIGTERM) }

// wasSignaled reports whether the process was killed by a signal.
func wasSignaled(ps *os.ProcessState) bool {
	ws, ok := ps.Sys().(syscall.WaitStatus)
	return ok && ws.Signaled()
}
