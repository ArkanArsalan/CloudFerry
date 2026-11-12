//go:build !unix

package rclonecmd

import "os"

// terminate has no graceful signal here, so it kills the process.
func terminate(p *os.Process) error { return p.Kill() }

// wasSignaled is not detectable here; the exit code and context are used.
func wasSignaled(ps *os.ProcessState) bool { return false }
