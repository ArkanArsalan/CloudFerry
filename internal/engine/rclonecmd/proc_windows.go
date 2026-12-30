//go:build windows

package rclonecmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Calls golang.org/x/sys/windows does not have.
var (
	kernel32              = windows.NewLazySystemDLL("kernel32.dll")
	procAttachConsole     = kernel32.NewProc("AttachConsole")
	procGetConsoleProcess = kernel32.NewProc("GetConsoleProcessList")
)

var consoleMu sync.Mutex

// How long cmd.exe gets to have its console, and what it runs: "echo(" prints a
// line without ever running a program named echo, and "pause" keeps it alive.
// Variables so that tests can use a cmd.exe that says nothing.
var (
	consoleWait   = 10 * time.Second
	consoleScript = "echo(&pause"
)

// ensureConsole gives this process a console if it has none: Ctrl+Break only
// reaches a child that shares one. AllocConsole would open a window, and hiding
// it does not work when Windows Terminal hosts consoles. So the console comes
// from a cmd.exe started without a window: this process joins it, and it lives
// as long as a process is attached to it.
func ensureConsole() error {
	consoleMu.Lock()
	defer consoleMu.Unlock()
	if len(consoleProcesses()) > 0 {
		return nil
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	// The line cmd prints says that it has its console. It stays until this
	// process has joined it, and ends if this process dies.
	ctx, cancel := context.WithTimeout(context.Background(), consoleWait)
	defer cancel()
	host := exec.CommandContext(ctx, filepath.Join(system, "cmd.exe"), "/d", "/c", consoleScript)
	host.Dir = system
	host.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if _, err := host.StdinPipe(); err != nil {
		return err
	}
	out, err := host.StdoutPipe()
	if err != nil {
		return err
	}
	if err := host.Start(); err != nil {
		return err
	}
	defer func() { _ = host.Process.Kill(); _ = host.Wait() }()
	if _, err := out.Read(make([]byte, 1)); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("cmd.exe had no console after %v", consoleWait)
		}
		return err
	}
	if r, _, err := procAttachConsole.Call(uintptr(host.Process.Pid)); r == 0 {
		return err
	}
	return nil
}

// consoleProcesses returns the PIDs attached to our console; none without one.
func consoleProcesses() []uint32 {
	pids := make([]uint32, 16)
	for {
		r, _, _ := procGetConsoleProcess.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
		n := int(r) // more than len(pids) if they did not fit
		if n <= len(pids) {
			return pids[:n]
		}
		pids = make([]uint32, n)
	}
}

// StartStoppable starts cmd so that Stop can ask it to end.
func StartStoppable(cmd *exec.Cmd) error { return startChild(cmd) }

// terminate asks a process started by startChild to stop gracefully (D-019,
// D-028): Ctrl+Break to its process group, which Go programs such as rclone
// read as os.Interrupt. It is killed if it cannot be asked.
func terminate(p *os.Process) error {
	// Windows gives the event only to processes on the caller's console and
	// reports success for any other, and for a group that has only just ended
	// (which then gets nothing: a test watches that). So ask who is there
	// instead of trusting the answer.
	if !slices.Contains(consoleProcesses(), uint32(p.Pid)) {
		return hardStop(p, errors.New("it is not on this console"))
	}
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(p.Pid)); err != nil {
		return hardStop(p, err)
	}
	return nil
}

// hardStop kills a process that cannot be asked to stop, and says so if it
// still ran: the next sync then has to recover.
func hardStop(p *os.Process, why error) error {
	err := p.Kill()
	if err == nil {
		slog.Warn("rclone was killed: Ctrl+Break could not be sent to it", "pid", p.Pid, "reason", why.Error())
	}
	return err
}

// wasSignaled reports whether Ctrl+Break ended the process before it could
// handle it: Windows then gives it this exit code. rclone handles the event
// and exits with a code of its own, and a killed process exits with 1, so the
// runner also relies on its context to know that it stopped the run.
func wasSignaled(ps *os.ProcessState) bool {
	return uint32(ps.ExitCode()) == uint32(windows.STATUS_CONTROL_C_EXIT)
}

// pidAlive reports whether a process with this PID runs. Anything but a clear
// "no" counts as alive, access denied included.
func pidAlive(pid int) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return !errors.Is(err, windows.ERROR_INVALID_PARAMETER) // no such process
	}
	defer windows.CloseHandle(h)
	ev, err := windows.WaitForSingleObject(h, 0)
	return err != nil || ev != windows.WAIT_OBJECT_0
}

// pidCmdline returns only the program path of pid: Windows has no supported
// way to read another process's arguments. For rclone, the configured program
// or one named like it, ok is therefore false, so that the caller cannot take a
// running bisync for something else and remove its lock.
func pidCmdline(pid int, rclone string) (cmdline string, ok bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 1<<15) // the longest path Windows has
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return "", false
	}
	path := windows.UTF16ToString(buf[:n])
	base := filepath.Base(path)
	if strings.Contains(strings.ToLower(base), "rclone") || strings.EqualFold(base, filepath.Base(rclone)) || sameFile(path, rclone) {
		return "", false
	}
	return path, true
}

// sameFile reports whether two paths lead to one file, as a link to rclone and
// rclone itself do.
func sameFile(a, b string) bool {
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(fa, fb)
}

// childJob holds every process startChild started. Windows ends them all when
// its last handle closes, which happens when this process ends in any way, so
// the handle is never closed.
var childJob = sync.OnceValues(func() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
})

// startChild starts cmd in its own process group, so that Ctrl+Break reaches
// only it, and in a job that ends it when this process dies. Without a console
// or the job it is not run.
func startChild(cmd *exec.Cmd) error {
	job, err := childJob()
	if err != nil {
		return fmt.Errorf("creating the job object: %w", err)
	}
	if err := ensureConsole(); err != nil {
		return fmt.Errorf("getting a console: %w", err)
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	// Suspended, so that it cannot run before it is in the job: if this process
	// dies in between, the child stays suspended and never touches a file.
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_SUSPENDED
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := adopt(job, cmd.Process); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return fmt.Errorf("putting the process in the job object: %w", err)
	}
	return nil
}

// adopt puts the suspended process p in the job and lets it run.
func adopt(job windows.Handle, p *os.Process) error {
	var assignErr error
	err := p.WithHandle(func(h uintptr) { assignErr = windows.AssignProcessToJobObject(job, windows.Handle(h)) })
	if err := errors.Join(err, assignErr); err != nil {
		return err
	}
	return resume(uint32(p.Pid))
}

// resume resumes the threads of a process started suspended. os/exec closes the
// handle of the first thread, so it is looked up again.
func resume(pid uint32) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	resumed := false
	for err = windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID != pid {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if err != nil {
			return err
		}
		_, err = windows.ResumeThread(thread)
		_ = windows.CloseHandle(thread)
		if err != nil {
			return err
		}
		resumed = true
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return err
	}
	if !resumed {
		return errors.New("no thread to resume")
	}
	return nil
}
