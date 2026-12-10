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
// the AppIndicator extension). Its menu: Open, "Sign in again…" (only while a
// pair needs it), Sync now, Pause/Resume all, Quit.
type tray struct {
	st     *application.SystemTray
	toggle *application.MenuItem
	menu   *application.Menu
	signIn *application.MenuItem

	mu     sync.Mutex
	needs  map[string]bool // pair -> needs a sign-in the app can do
	paused map[string]bool // pair -> paused, from state events
	up     bool

	label, tip  string // last values shown
	shownSignIn bool
}

func newTray(app *application.App, svc *bridge.Service, icon []byte, show, signIn func()) *tray {
	t := &tray{paused: map[string]bool{}, needs: map[string]bool{}}
	t.st = app.SystemTray.New()
	t.st.SetIcon(icon)
	t.st.SetTooltip(appName())
	t.tip = appName()
	t.menu = app.NewMenu()
	t.menu.Add("Open " + appName()).OnClick(func(*application.Context) { show() })
	t.signIn = t.menu.Add("Sign in again…").OnClick(func(*application.Context) { signIn() })
	t.signIn.SetHidden(true)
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
			t.paused, t.needs = map[string]bool{}, map[string]bool{}
		}
	case api.Event:
		if d.Kind == "state" {
			var p api.Pair
			if json.Unmarshal(d.Data, &p) == nil {
				t.paused[d.Pair] = p.Paused
				t.needs[d.Pair] = needsSignIn(p)
			}
		}
	}
	label, tip := "Pause all", appName()
	if t.allPaused() {
		label = "Resume all"
	}
	if !t.up {
		tip = appName() + ": not running"
	}
	changedLabel, changedTip := label != t.label, tip != t.tip
	t.label, t.tip = label, tip
	signIn := false
	for _, n := range t.needs {
		signIn = signIn || n
	}
	changedSignIn := signIn != t.shownSignIn
	t.shownSignIn = signIn
	t.mu.Unlock()
	if changedLabel {
		t.toggle.SetLabel(label)
	}
	if changedSignIn {
		t.signIn.SetHidden(!signIn)
	}
	if changedLabel || changedSignIn {
		t.menu.Update()
	}
	if changedTip {
		t.st.SetTooltip(tip)
	}
}

// needsSignIn: the pair waits for a sign-in that the app can do.
func needsSignIn(p api.Pair) bool { return p.State == "auth-required" && p.CanSignIn }
