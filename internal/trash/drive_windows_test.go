//go:build windows

package trash

import "golang.org/x/sys/windows"

var errOtherDrive error = windows.ERROR_NOT_SAME_DEVICE
