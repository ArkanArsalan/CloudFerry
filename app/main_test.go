package main

import (
	"os"
	"strings"
	"testing"
)

// GNOME matches the window to its launcher by app id (#9): the release app id
// must be the launcher's StartupWMClass, or the dock shows no icon.
func TestReleaseAppIDMatchesLauncher(t *testing.T) {
	t.Setenv("CLOUDFERRY_APP_DEV", "")
	id := linuxOptions().ApplicationID
	if id != linuxAppID {
		t.Fatalf("ApplicationID = %q, want %s", id, linuxAppID)
	}
	t.Setenv("CLOUDFERRY_APP_DEV", "1")
	if dev := linuxOptions().ApplicationID; dev == id {
		t.Errorf("dev app id = release id %q; the test app must not share it", dev)
	}
	desktop, err := os.ReadFile("../packaging/desktop/cloudferry-app.desktop")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, line := range strings.Split(string(desktop), "\n") {
		if strings.TrimSpace(line) == "StartupWMClass="+id { // a Windows checkout ends lines with CR LF
			found = true
		}
	}
	if !found {
		t.Errorf("launcher has no StartupWMClass=%s line", id)
	}
}
