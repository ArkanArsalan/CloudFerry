// Command cloudferry-app is the CloudFerry desktop app (preview): a window and
// a tray icon that show what the running daemon reports (docs/API.md). It never
// runs rclone itself. If no daemon answers at startup, on Linux it asks systemd
// to start the packaged per-user cloudferry.service once; on Windows it starts
// the cloudferry.exe of its own folder and keeps it running (os_windows.go).
package main

import (
	"context"
	"embed"
	"log"
	"os"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/app/internal/bridge"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var icon []byte

// filesDropped is the data of the "files-dropped" event; Target is the cloud
// folder of the element they were dropped on.
type filesDropped struct {
	Paths  []string `json:"paths"`
	Target string   `json:"target"`
}

// emitter sends bridge events to the frontend and to the tray.
type emitter struct {
	app  *application.App
	tray *tray
}

func (e *emitter) Emit(name string, data any) {
	e.app.Event.Emit(name, data)
	e.tray.observe(name, data)
}

// instanceID is the single-instance key. `make app-dev` sets CLOUDFERRY_APP_DEV=1
// so a development copy can run next to the installed app instead of handing
// off to it.
func instanceID() string {
	id := "io.github.arkanarsalan.cloudferry.app"
	if devMode() {
		id += ".dev"
	}
	return id
}

// devMode is true for `make app-dev`. It gets its own GTK application ID too:
// GTK otherwise derives the same one (org.wails.CloudFerry) from the name and
// D-Bus would hand the launch to the installed app.
func devMode() bool { return os.Getenv("CLOUDFERRY_APP_DEV") != "" }

// appName is shown in the window title and the tray, so a test copy cannot be
// mistaken for the installed app.
func appName() string {
	if devMode() {
		return "CloudFerry TEST"
	}
	return "CloudFerry"
}

// runtimeDir is where the daemon socket is. A dev copy may be pointed at another
// daemon (scripts/app-dev.sh) with CLOUDFERRY_APP_RUNTIME_DIR.
func runtimeDir() string {
	if v := os.Getenv("CLOUDFERRY_APP_RUNTIME_DIR"); devMode() && v != "" {
		return v
	}
	return bridge.DefaultRuntimeDir()
}

// linuxAppID must equal the launcher's StartupWMClass: GNOME matches the window
// to its launcher by this id, so without it the dock shows no icon (#9).
const linuxAppID = "io.github.arkanarsalan.cloudferry"

func linuxOptions() application.LinuxOptions {
	o := application.LinuxOptions{DisableQuitOnLastWindowClosed: true, ApplicationID: linuxAppID}
	if devMode() {
		o.ApplicationID = "io.github.arkanarsalan.cloudferry.app.dev"
	}
	return o
}

func main() {
	beforeApp()
	em := &emitter{}
	svc := bridge.New(bridge.SocketPath(runtimeDir()), em)
	updates := newLaterUpdates()
	bridge.UseUpdates(svc, updates)
	// Read at the start: Linux marks a replaced program as deleted.
	appPath := startPath()
	// Set by the updater when a new version is installed: start it after the app quit.
	var relaunch atomic.Bool

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Built below; a second launch is handed over only once the app runs.
	var acts *actions
	// What File Explorer's menu asks of this first start.
	first, asked := menuAction(os.Args)

	var window *application.WebviewWindow
	show := func() {
		window.Show()
		window.Restore()
		window.Focus()
	}
	var app *application.App
	app = application.New(application.Options{
		Name:        "CloudFerry",
		Description: "Carries your files between your cloud and your desktop, both ways.",
		Services:    []application.Service{application.NewService(svc)},
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		// A second launch brings the first window back instead of starting another app.
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: instanceID(),
			OnSecondInstanceLaunch: func(d application.SecondInstanceData) {
				// d.Args is the second process's os.Args (program name first).
				if quitAsked(d.Args) {
					updates.Cancel() // a download or a wait; the setup takes over
					app.Quit()
					return
				}
				if a, asked := menuAction(d.Args); asked {
					go acts.do(ctx, a)
					return
				}
				if showSecond(d.Args) {
					show()
				}
				if l := parseLaunch(d.Args); l.View != "" {
					em.Emit(EventNavigate, l)
				}
			},
		},
		Linux:   linuxOptions(),
		Windows: windowsOptions(),
	})
	// Asked to end the app that runs, and none does.
	if quitAsked(os.Args) {
		return
	}
	em.app = app
	bridge.UsePickers(svc, pickers{app})

	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  appName(),
		Width:  760,
		Height: 720,
		URL:    startURL(parseLaunch(os.Args)),
		// A login start stays in the tray unless it asks for a view.
		Hidden: (background(os.Args) || asked) && parseLaunch(os.Args).View == "",
		// Files dragged in from the computer, uploaded by the Cloud tab.
		EnableFileDrop: true,
	})
	window.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		d := filesDropped{Paths: e.Context().DroppedFiles()}
		if t := e.Context().DropTargetDetails(); t != nil {
			d.Target = t.Attributes["data-drop-path"]
		}
		app.Event.Emit("files-dropped", d)
	})
	// Closing the window hides it; the tray menu (or a second launch) brings it
	// back and "Quit" really quits.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})

	view := func(name string) func() {
		return func() {
			show()
			em.Emit(EventNavigate, Launch{View: name})
		}
	}
	showUpdate := view("update")
	quit := func() { quitUnlessInstalling(updates, showUpdate, app.Quit) }
	em.tray = newTray(app, svc, icon, show, view("signin"), showUpdate, quit)

	acts = &actions{
		daemon:    &api.Client{SocketPath: bridge.SocketPath(runtimeDir())},
		openCloud: svc.OpenInCloud,
		conflicts: func(path string) {
			show()
			em.Emit(EventNavigate, Launch{View: "conflicts", Path: path})
		},
		report:    func(m string) { app.Dialog.Error().SetTitle(appName()).SetMessage(m).Show() },
		wait:      actionWait,
		pauseWait: actionPauseWait,
		poll:      actionPoll,
	}
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go func() {
			startDaemon(ctx, app, appPath, svc, updates)
			bridge.Follow(ctx, svc)
		}()
		// The page of this first start may not listen yet, so conflicts are
		// asked for in its address, as with --view.
		own := *acts
		own.conflicts = func(path string) {
			window.SetURL(startURL(Launch{View: "conflicts", Path: path}))
			show()
		}
		go own.do(ctx, first)
		go followUpdates(ctx, updates, svc, em, appPath, func(version string) {
			log.Printf("update to %s: ending, so that the new version can start", version)
			relaunch.Store(true)
			app.Quit()
		})
	})
	err := app.Run()
	if relaunch.Load() {
		// Returns only if the new program could not take over this process.
		err = relaunchApp(appPath)
	}
	if err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
