//go:build unix && !linux

package rclonecmd

import "syscall"

// setPdeathsig does nothing: only Linux has parent-death signals.
func setPdeathsig(*syscall.SysProcAttr) {}
