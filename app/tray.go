package main

import (
	"encoding/json"
	"log"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/app/internal/bridge"
	"github.com/ArkanArsalan/CloudFerry/app/internal/update"
)

// tray is the system tray icon (StatusNotifierItem over D-Bus, so GNOME needs
// the AppIndicator extension). Its menu: Open, "Sign in again…" (only while a
// pair needs it), "Update to <version>…" (only while one can be installed), Sync
// now, Pause/Resume all, Quit.
type tray struct {
	st     *application.SystemTray
	toggle *application.MenuItem
	signIn *application.MenuItem
	update *application.MenuItem

	mu     sync.Mutex
	needs  map[string]bool // pair -> needs a sign-in the app can do
	paused map[string]bool // pair -> paused, from state events
	up     bool

	updateState update.State
	shown       trayView
	applying    bool                    // a goroutine is in apply
	show        func(old, new trayView) // set, or a fake in the tests
}

// trayView is what of the tray changes.
type trayView struct {
	toggle, tip string
	signIn      bool
	update      string // label of the update item, "" hides it
}

func newTray(app *application.App, svc *bridge.Service, icon []byte, show, signIn, showUpdate, quit func()) *tray {
	t := &tray{paused: map[string]bool{}, needs: map[string]bool{}}
	t.st = app.SystemTray.New()
	t.st.SetIcon(icon)
	t.st.SetTooltip(appName())
	menu := app.NewMenu()
	menu.Add("Open " + appName()).OnClick(func(*application.Context) { show() })
	t.signIn = menu.Add("Sign in again…").OnClick(func(*application.Context) { signIn() })
	t.signIn.SetHidden(true)
	t.update = menu.Add("Update…").OnClick(func(*application.Context) { showUpdate() })
	t.update.SetHidden(true)
	menu.AddSeparator()
	menu.Add("Sync now").OnClick(func(*application.Context) { logErr(svc.SyncAll()) })
	t.shown = trayView{toggle: "Pause all", tip: appName()}
	t.show = t.set
	t.toggle = menu.Add("Pause all").OnClick(func(*application.Context) {
		t.mu.Lock()
		resume := t.allPaused()
		t.mu.Unlock()
		if resume {
			logErr(svc.ResumeAll())
		} else {
			logErr(svc.PauseAll())
		}
	})
	menu.AddSeparator()
	menu.Add("Quit").OnClick(func(*application.Context) { quit() })
	t.st.SetMenu(menu)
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

// observe follows the bridge events to keep the menu and tooltip right.
func (t *tray) observe(name string, data any) {
	if t == nil {
		return
	}
	t.mu.Lock()
	switch d := data.(type) {
	case update.State:
		t.updateState = d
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
	t.apply()
}

// view is what the tray should show. Caller holds t.mu.
func (t *tray) view() trayView {
	v := trayView{toggle: "Pause all", tip: appName()}
	if t.allPaused() {
		v.toggle = "Resume all"
	}
	if !t.up {
		v.tip = appName() + ": not running"
	}
	for _, n := range t.needs {
		v.signIn = v.signIn || n
	}
	if label, visible := updateItem(t.updateState); visible {
		v.update = label
	}
	return v
}

// apply shows what changed. It is called with t.mu held and releases it. One
// caller at a time applies, so that an older view cannot overwrite a newer one,
// and no lock is held while Wails is called.
func (t *tray) apply() {
	if t.applying {
		t.mu.Unlock()
		return
	}
	t.applying = true
	for next := t.view(); next != t.shown; next = t.view() {
		old := t.shown
		t.shown = next
		t.mu.Unlock()
		t.show(old, next)
		t.mu.Lock()
	}
	t.applying = false
	t.mu.Unlock()
}

// set changes the items. Each of them updates the menu on D-Bus itself; never
// call Menu.Update, which builds a GTK menu and takes the items away from it.
func (t *tray) set(old, next trayView) {
	if next.toggle != old.toggle {
		t.toggle.SetLabel(next.toggle)
	}
	if next.signIn != old.signIn {
		t.signIn.SetHidden(!next.signIn)
	}
	if next.update != old.update {
		if next.update != "" {
			t.update.SetLabel(next.update)
		}
		t.update.SetHidden(next.update == "")
	}
	if next.tip != old.tip {
		t.st.SetTooltip(next.tip)
	}
}

// updateItem is the menu entry for a release that can be installed.
func updateItem(s update.State) (label string, visible bool) {
	return "Update to " + s.Version + "…", s.Phase == update.PhaseAvailable || s.Phase == update.PhaseFailed
}

// needsSignIn: the pair waits for a sign-in that the app can do.
func needsSignIn(p api.Pair) bool { return p.State == "auth-required" && p.CanSignIn }
