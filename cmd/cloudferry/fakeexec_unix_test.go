//go:build !windows

package main

import (
	"os"
	"syscall"
)

// execReal is "exec" of a shell.
func execReal(real string, args []string) {
	die(99, syscall.Exec(real, append([]string{real}, args...), os.Environ()).Error())
}
