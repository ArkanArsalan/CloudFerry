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

// emitter sends bridge events to the frontend and to the tray.
type emitter struct {
	app  *application.App
	tray *tray
}

func (e *emitter) Emit(name string, data any) {
	e.app.Event.Emit(name, data)
	e.tray.observe(name, data)
}

func main() {
	em := &emitter{}
	svc := bridge.New(bridge.SocketPath(bridge.DefaultRuntimeDir()), em)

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
			UniqueID: "io.github.arkanarsalan.cloudferry.app",
			OnSecondInstanceLaunch: func(d application.SecondInstanceData) {
				show()
				// d.Args is the second process's os.Args (program name first).
				if l := parseLaunch(d.Args); l.View != "" {
					em.Emit(EventNavigate, l)
				}
			},
		},
		Linux: application.LinuxOptions{DisableQuitOnLastWindowClosed: true},
	})
	em.app = app

	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "CloudFerry",
		Width:  760,
		Height: 720,
		URL:    startURL(parseLaunch(os.Args)),
	})
	// Closing the window hides it; the tray menu (or a second launch) brings it
	// back and "Quit" really quits.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})

	em.tray = newTray(app, svc, icon, show)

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
