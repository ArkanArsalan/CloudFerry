package main

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/app/internal/bridge"
	"github.com/ArkanArsalan/CloudFerry/app/internal/update"
)

const daemonName = "cloudferry.exe"

// interruptedText: the setup was cut off while it replaced the programs.
const interruptedText = "The last update of CloudFerry was interrupted, so its parts may be of two versions. " +
	"Download CloudFerry from https://github.com/ArkanArsalan/CloudFerry/releases and run the setup again."

// quitAsked: CloudFerry's setup and uninstaller close the app with "--quit".
func quitAsked(args []string) bool { return len(args) == 2 && args[1] == "--quit" }

// beforeApp runs before a second launch hands over to the first one and ends.
func beforeApp() {
	// First: nothing may be started while the app sits in a folder of the user.
	away := toOwnFolder()
	// The user started this process, so Windows lets it come to the front. It
	// passes that on, or the window of the app that runs would only blink in the
	// taskbar.
	const anyProcess = ^uintptr(0) // ASFW_ANY
	_, _, _ = windows.NewLazySystemDLL("user32.dll").NewProc("AllowSetForegroundWindow").Call(anyProcess)
	// A program without a console has nowhere to write its messages to.
	if f, err := bridge.OpenLog(bridge.StateDir(os.Getenv), "app.log"); err == nil {
		log.SetOutput(f)
	}
	logAway(away)
	// Started by a click while the setup replaces the programs: it starts the
	// app itself when it is done.
	if update.Installing() && !quitAsked(os.Args) {
		log.Print("CloudFerry Setup is replacing the programs: not starting")
		os.Exit(0)
	}
}

// toOwnFolder makes the program's folder the current one. File Explorer starts
// the app in the folder that was clicked, and a file dialog may move it: while
// the app, or a program it started, is in a folder, nobody can rename or delete
// that folder, and a rename that comes from the cloud fails.
func toOwnFolder() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return os.Chdir(filepath.Dir(exe))
}

// leaveFolder is toOwnFolder after a file dialog.
func leaveFolder() { logAway(toOwnFolder()) }

func logAway(err error) {
	if err != nil {
		log.Printf("cannot leave the folder the app is in: %v", err)
	}
}

// menuAction is what File Explorer's right-click menu asks for.
func menuAction(args []string) (action, bool) { return parseAction(args) }

func windowsOptions() application.WindowsOptions {
	return application.WindowsOptions{
		// Closing the window hides it; only "Quit" ends the app.
		DisableQuitOnLastWindowClosed: true,
		WebviewUserDataPath:           webviewDir(os.Getenv),
	}
}

// webviewDir is where WebView2 keeps its files: beside CloudFerry's data, not
// in the roaming profile (Wails' choice), and apart for a test copy. "" leaves
// the choice to Wails.
func webviewDir(getenv func(string) string) string {
	name := "webview"
	if devMode() {
		name += "-dev"
	}
	if v := getenv("XDG_DATA_HOME"); filepath.IsAbs(v) {
		return filepath.Join(v, "cloudferry", name)
	}
	if v := getenv("LOCALAPPDATA"); filepath.IsAbs(v) {
		return filepath.Join(v, "CloudFerry", name)
	}
	return ""
}

// installing: an update replaces the programs, so the daemon is not started.
func installing(u bridge.Updates) bool {
	p := u.State().Phase
	return p == update.PhaseInstalling || p == update.PhaseRestarting
}

// startDaemon keeps the daemon next to the app running while the app runs.
func startDaemon(ctx context.Context, app *application.App, appPath string, svc *bridge.Service, updates bridge.Updates) {
	if update.Interrupted(filepath.Dir(appPath)) {
		log.Print(interruptedText)
		go app.Dialog.Error().SetTitle(appName()).SetMessage(interruptedText).Show()
	}
	go bridge.EnsureDaemon(ctx, svc, bridge.DaemonOptions{
		Dir:        filepath.Dir(appPath),
		LogDir:     bridge.StateDir(os.Getenv),
		Installing: func() bool { return installing(updates) },
		Report: func(message string) {
			app.Dialog.Error().SetTitle(appName()).SetMessage(message).Show()
		},
	})
}

// relaunchApp does nothing: the setup that runs replaces the programs and
// starts the new app (update.Options.Relaunch only ends this one).
func relaunchApp(string) error { return nil }
