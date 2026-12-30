//go:build windows

package e2e

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// The daemon runs as the app will start it: on a console of its own without a
// window. It is also the first of its process group, so that Ctrl+Break can be
// sent to it alone.
func daemonAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
}

const breakPID = "CF_E2E_BREAK_PID"

// stopDaemon sends Ctrl+Break to the daemon. Only a process on the daemon's
// console can, so a helper joins it; this process keeps its own console.
func stopDaemon(p *os.Process) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	helper := exec.Command(self)
	helper.Env = append(os.Environ(), breakPID+"="+strconv.Itoa(p.Pid))
	if out, err := helper.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

func runStopHelper() {
	pid, err := strconv.Atoi(os.Getenv(breakPID))
	if err != nil {
		return // not the helper
	}
	if err := sendBreak(uint32(pid)); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	os.Exit(0)
}

func sendBreak(pid uint32) error {
	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	_, _, _ = kernel32.NewProc("FreeConsole").Call()
	if r, _, err := kernel32.NewProc("AttachConsole").Call(uintptr(pid)); r == 0 {
		return fmt.Errorf("AttachConsole(%d): %w", pid, err)
	}
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, pid)
}

// systemEnv is what Windows and its programs need: every folder of the profile
// lies inside the test's folder.
func systemEnv(t *testing.T, root, home string) []string {
	t.Helper()
	env := []string{"USERPROFILE=" + home}
	for name, dir := range map[string]string{"APPDATA": "ar", "LOCALAPPDATA": "al", "TEMP": "tm", "TMP": "tm"} {
		p := filepath.Join(root, dir)
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		env = append(env, name+"="+p)
	}
	for _, name := range []string{"SystemRoot", "SystemDrive", "ComSpec", "PATHEXT"} {
		env = append(env, name+"="+os.Getenv(name))
	}
	return env
}

// execReal runs the real rclone and ends as it does: Windows cannot replace a
// process. Ctrl+Break reaches both, and rclone decides when to end. The
// daemon's job object holds both too.
func execReal(real string, args []string) {
	signal.Notify(make(chan os.Signal, 1), os.Interrupt) // taken and ignored
	cmd := exec.Command(real, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		fmt.Fprintln(os.Stderr, "wrapper:", err)
		os.Exit(99)
	}
	os.Exit(cmd.ProcessState.ExitCode())
}

// killSelf ends the wrapper as the Task Manager ends rclone.
func killSelf() {
	if p, err := os.FindProcess(os.Getpid()); err == nil {
		_ = p.Kill()
	}
	select {}
}

// killedText is what a sync says about an rclone that was killed: Windows has
// no signals, so only the exit code, 1, is left.
const killedText = "exit code 1"

type failure struct{ mode, wantText string }

// STATUS_CONTROL_C_EXIT: Ctrl+Break before rclone could take it.
var extraFailures = map[string]failure{"ctrl-break": {"exit 3221225786", "interrupted"}}

// caselessNames: names that differ only in capitals are one file.
const caselessNames = true
