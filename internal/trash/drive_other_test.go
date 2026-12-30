//go:build !windows

package trash

import "syscall"

var errOtherDrive error = syscall.EXDEV
