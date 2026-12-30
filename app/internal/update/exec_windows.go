package update

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// outputFile is where a command writes to; done removes it. Windows cannot
// remove an open file.
func outputFile() (f *os.File, done func(), err error) {
	f, err = os.CreateTemp("", "cloudferry-output-*")
	if err != nil {
		return nil, nil, err
	}
	return f, func() { _ = f.Close(); _ = os.Remove(f.Name()) }, nil
}

// noWindow keeps a console program from showing a window: the app has no
// console it could share.
func noWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
