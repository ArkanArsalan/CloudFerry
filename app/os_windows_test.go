package main

import (
	"testing"

	"github.com/ArkanArsalan/CloudFerry/app/internal/bridge"
	"github.com/ArkanArsalan/CloudFerry/app/internal/update"
)

func TestWindowsWebviewDir(t *testing.T) {
	for _, tt := range []struct {
		dev  string
		env  map[string]string
		want string
	}{
		{"", map[string]string{"LOCALAPPDATA": `C:\l`}, `C:\l\CloudFerry\webview`},
		{"1", map[string]string{"LOCALAPPDATA": `C:\l`}, `C:\l\CloudFerry\webview-dev`},
		{"", map[string]string{"LOCALAPPDATA": `C:\l`, "XDG_DATA_HOME": `D:\d`}, `D:\d\cloudferry\webview`},
		{"", nil, ""},
	} {
		t.Setenv("CLOUDFERRY_APP_DEV", tt.dev)
		if got := webviewDir(func(k string) string { return tt.env[k] }); got != tt.want {
			t.Errorf("dev=%q %v: %q, want %q", tt.dev, tt.env, got, tt.want)
		}
	}
}

func TestWindowsClosingTheWindowDoesNotQuit(t *testing.T) {
	if !windowsOptions().DisableQuitOnLastWindowClosed {
		t.Error("closing the window would quit the app")
	}
}

// fixedUpdates stands at one phase.
type fixedUpdates struct {
	bridge.Updates
	phase update.Phase
}

func (f fixedUpdates) State() update.State { return update.State{Phase: f.phase} }

func TestWindowsNoDaemonStartWhileAnUpdateInstalls(t *testing.T) {
	for p, want := range map[update.Phase]bool{
		update.PhaseIdle: false, update.PhaseAvailable: false, update.PhaseDownloading: false, update.PhaseWaiting: false,
		update.PhaseFailed: false, update.PhaseInstalling: true, update.PhaseRestarting: true,
	} {
		l := newLaterUpdates()
		l.set(fixedUpdates{phase: p})
		if got := installing(l); got != want {
			t.Errorf("%s: installing = %v", p, got)
		}
	}
}

// Explorer puts a drive as "C:\" into the command line; Windows reads \" as a
// quote there.
func TestMenuActionOnADrive(t *testing.T) {
	for _, args := range [][]string{{"app", "--action", "sync", "--path", `C:"`}, {"app", "--action", "sync", "--path", `C:\`}} {
		if a, _ := menuAction(args); a != (action{"sync", `C:\`}) {
			t.Errorf("menuAction(%q) = %+v", args, a)
		}
	}
}
