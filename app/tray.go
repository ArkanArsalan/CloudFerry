package main

import (
	"encoding/json"
	"log"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/app/internal/bridge"
)

// tray is the system tray icon (StatusNotifierItem over D-Bus, so GNOME needs
// the AppIndicator extension). Its menu: Open, Sync now, Pause/Resume all, Quit.
type tray struct {
	st     *application.SystemTray
	toggle *application.MenuItem
	menu   *application.Menu

	mu     sync.Mutex
	paused map[string]bool // pair -> paused, from state events
	up     bool

	label, tip string // last values shown
}

func newTray(app *application.App, svc *bridge.Service, icon []byte, show func()) *tray {
	t := &tray{paused: map[string]bool{}}
	t.st = app.SystemTray.New()
	t.st.SetIcon(icon)
	t.st.SetTooltip("CloudFerry")
	t.tip = "CloudFerry"
	t.menu = app.NewMenu()
	t.menu.Add("Open CloudFerry").OnClick(func(*application.Context) { show() })
	t.menu.AddSeparator()
	t.menu.Add("Sync now").OnClick(func(*application.Context) { logErr(svc.SyncAll()) })
	t.label = "Pause all"
	t.toggle = t.menu.Add("Pause all").OnClick(func(*application.Context) {
		t.mu.Lock()
		resume := t.allPaused()
		t.mu.Unlock()
		if resume {
			logErr(svc.ResumeAll())
		} else {
			logErr(svc.PauseAll())
		}
	})
	t.menu.AddSeparator()
	t.menu.Add("Quit").OnClick(func(*application.Context) { app.Quit() })
	t.st.SetMenu(t.menu)
	t.st.OnClick(show)
	return t
}

func logErr(err error) {
	if err != nil {
		log.Print(err)
	}
}

// allPaused: there are pairs and all of them are paused. Caller holds t.mu.
func (t *tray) allPaused() bool {
	if len(t.paused) == 0 {
		return false
	}
	for _, p := range t.paused {
		if !p {
			return false
		}
	}
	return true
}

// observe follows the bridge events to keep the menu label and tooltip right.
func (t *tray) observe(name string, data any) {
	if t == nil {
		return
	}
	t.mu.Lock()
	switch d := data.(type) {
	case bridge.DaemonState:
		t.up = d.Up
		if !d.Up {
			t.paused = map[string]bool{}
		}
	case api.Event:
		if d.Kind == "state" {
			var p api.Pair
			if json.Unmarshal(d.Data, &p) == nil {
				t.paused[d.Pair] = p.Paused
			}
		}
	}
	label, tip := "Pause all", "CloudFerry"
	if t.allPaused() {
		label = "Resume all"
	}
	if !t.up {
		tip = "CloudFerry: not running"
	}
	changedLabel, changedTip := label != t.label, tip != t.tip
	t.label, t.tip = label, tip
	t.mu.Unlock()
	if changedLabel {
		t.toggle.SetLabel(label)
		t.menu.Update()
	}
	if changedTip {
		t.st.SetTooltip(tip)
	}
}
