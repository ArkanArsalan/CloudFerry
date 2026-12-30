//go:build !unix && !windows

package rclonecmd

import (
	"os"
	"os/exec"
)

// terminate has no graceful signal here, so it kills the process.
func terminate(p *os.Process) error { return p.Kill() }

// wasSignaled is not detectable here; the exit code and context are used.
func wasSignaled(ps *os.ProcessState) bool { return false }

// pidAlive always says yes here, so no lock file is ever removed.
func pidAlive(pid int) bool { return true }

// pidCmdline is unavailable here.
func pidCmdline(int, string) (string, bool) { return "", false }

// StartStoppable starts cmd; Stop can only kill it here.
func StartStoppable(cmd *exec.Cmd) error { return cmd.Start() }

// startChild just starts cmd: there is no parent-death signal here.
func startChild(cmd *exec.Cmd) error { return cmd.Start() }
