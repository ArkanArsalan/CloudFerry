// Command cloudferry-app is the CloudFerry desktop app (preview): a window and
// a tray icon that show what the running daemon reports (docs/API.md). It never
// runs rclone itself; if no daemon answers at startup it asks systemd to start
// the packaged per-user cloudferry.service once.
package main

import (
	"context"
	"embed"
	"log"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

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
	em := &emitter{}
	svc := bridge.New(bridge.SocketPath(runtimeDir()), em)

	var window *application.WebviewWindow
	show := func() {
		window.Show()
		window.Restore()
		window.Focus()
	}
	app := application.New(application.Options{
		Name:        "CloudFerry",
		Description: "Carries your files between your cloud and your desktop, both ways.",
		Services:    []application.Service{application.NewService(svc)},
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		// A second launch brings the first window back instead of starting another app.
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: instanceID(),
			OnSecondInstanceLaunch: func(d application.SecondInstanceData) {
				// d.Args is the second process's os.Args (program name first).
				if showSecond(d.Args) {
					show()
				}
				if l := parseLaunch(d.Args); l.View != "" {
					em.Emit(EventNavigate, l)
				}
			},
		},
		Linux: linuxOptions(),
	})
	em.app = app
	bridge.UsePickers(svc, pickers{app})

	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  appName(),
		Width:  760,
		Height: 720,
		URL:    startURL(parseLaunch(os.Args)),
		// A login start stays in the tray unless it asks for a view.
		Hidden: background(os.Args) && parseLaunch(os.Args).View == "",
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

	em.tray = newTray(app, svc, icon, show, func() {
		show()
		em.Emit(EventNavigate, Launch{View: "signin"})
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go func() {
			bridge.EnsureDaemon(svc, bridge.ExecRunner)
			bridge.Follow(ctx, svc)
		}()
	})
	if err := app.Run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
