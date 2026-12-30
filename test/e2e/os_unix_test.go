//go:build !windows

package e2e

import (
	"fmt"
	"os"
	"syscall"
	"testing"
)

func daemonAttr() *syscall.SysProcAttr { return nil }

// stopDaemon asks the daemon to stop, as systemd does.
func stopDaemon(p *os.Process) error { return p.Signal(syscall.SIGTERM) }

func runStopHelper() {}

// systemEnv is what the system's programs need besides HOME and XDG.
func systemEnv(*testing.T, string, string) []string { return nil }

// execReal replaces the wrapper by the real rclone.
func execReal(real string, args []string) {
	err := syscall.Exec(real, append([]string{real}, args...), os.Environ())
	fmt.Fprintln(os.Stderr, "wrapper:", err)
	os.Exit(99)
}

// killSelf ends the wrapper as "kill -9" ends rclone.
func killSelf() {
	_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	select {}
}

// killedText is what a sync says about an rclone that was killed.
const killedText = "interrupted"

type failure struct{ mode, wantText string }

var extraFailures map[string]failure

// caselessNames: names that differ only in capitals are one file.
const caselessNames = false
