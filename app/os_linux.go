package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"syscall"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/ArkanArsalan/CloudFerry/app/internal/bridge"
)

const daemonName = "cloudferry"

// beforeApp has nothing to prepare on Linux.
func beforeApp() {}

// leaveFolder: a folder in use can be renamed and deleted here.
func leaveFolder() {}

// menuAction: the file manager's menu on Linux is the Nautilus extension, which
// asks the daemon itself.
func menuAction([]string) (action, bool) { return action{}, false }

// quitAsked: only the Windows setup asks the app to end this way.
func quitAsked([]string) bool { return false }

func windowsOptions() application.WindowsOptions { return application.WindowsOptions{} }

// startDaemon asks systemd once for the daemon if nobody answers.
func startDaemon(_ context.Context, _ *application.App, _ string, svc *bridge.Service, _ bridge.Updates) {
	bridge.EnsureDaemon(svc, bridge.ExecRunner)
}

// relaunchApp starts the new version after the app quit.
func relaunchApp(appPath string) error { return restart(appPath, syscall.Exec, (*exec.Cmd).Start) }

// restart replaces this process with the program at appPath and shows its
// window. The new argument list drops --background of the old start. If that
// fails, it starts the program as a process of its own, once; the caller then
// exits, which frees the single instance name long before the new copy asks.
func restart(appPath string, execve func(string, []string, []string) error, start func(*exec.Cmd) error) error {
	argv := []string{"cloudferry-app", "--view=updated"}
	err := execve(appPath, argv, os.Environ())
	if err == nil {
		return nil
	}
	log.Printf("start the new version in this process: %v", err)
	// No Stdin, Stdout or Stderr: no pipes to this process.
	if err := start(&exec.Cmd{Path: appPath, Args: argv, SysProcAttr: &syscall.SysProcAttr{Setsid: true}}); err != nil {
		return fmt.Errorf("start the new version: %w", err)
	}
	return nil
}
