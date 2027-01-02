package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// onWindows picks the literal that this system must show: Windows has neither
// "login" nor "~/", and the Linux texts do not change.
func onWindows(linux, windows string) string {
	if runtime.GOOS == "windows" {
		return windows
	}
	return linux
}

// privateFile is the mode of a private file that can be written: Windows has no
// mode bits, and Go shows only whether a file is read-only.
func privateFile() os.FileMode {
	if runtime.GOOS == "windows" {
		return 0o666
	}
	return 0o600
}

func TestStartupWordsOfWindowsAndLinux(t *testing.T) {
	when := onWindows("at login", "when you sign in")
	svc := &loginSvc{managed: true}
	dir := t.TempDir()
	s := testStartup(dir, svc)
	note := func(enabled, choice bool) string {
		svc.enabled = enabled
		if err := saveStartup(s.path, choice); err != nil {
			t.Fatal(err)
		}
		return s.get().Note
	}
	if got, want := note(true, false), "The system still starts CloudFerry "+when; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if got, want := note(false, true), "The system does not start CloudFerry "+when; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	svc.trayErr = errors.New("denied")
	v, err := s.set(true)
	if want := "Could not change the tray icon " + when + ": denied"; err != nil || v.Note != want {
		t.Errorf("%q %v, want %q", v.Note, err, want)
	}
	newTestEnv(t)
	var stderr bytes.Buffer
	resetStartup(svc, &stderr)
	if want := "cannot switch on the tray icon " + when + ": denied"; !strings.Contains(stderr.String(), want) {
		t.Errorf("%q, want %q", stderr.String(), want)
	}
}

func TestHomeFolderWordsOfWindowsAndLinux(t *testing.T) {
	name := func(folder string) string { return onWindows("~/"+folder, `%USERPROFILE%\`+folder) }
	var help bytes.Buffer
	if code := run([]string{"folders", "help"}, &help, &help); code != 0 || !strings.Contains(help.String(), "sync "+name("<folder>")+" two-way") ||
		!strings.Contains(help.String(), "stop syncing it; "+name("<folder>")+" and the cloud copy") {
		t.Errorf("%d %q", code, help.String())
	}
	e, cloud := homeModeEnv(t)
	stop, sock := e.startDaemon(t)
	defer stop()
	home := func(args ...string) (int, string, string) {
		var out, errs bytes.Buffer
		code := run(append([]string{"folders", "home", args[0], "--config", e.cfg}, args[1:]...), &out, &errs)
		return code, out.String(), errs.String()
	}
	code, out, errs := home("on", "--yes", "t", "Documents")
	for _, want := range []string{"Checking what differs in " + name("Documents") + " ...\n",
		"Setting up " + name("Documents") + " in the background", name("Documents") + " is on; the pair syncs it now.\n"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("home on: %d %q %q, want %q", code, out, errs, want)
		}
	}
	code, out, errs = home("off", "t", "Documents")
	if want := name("Documents") + " is off. It and the cloud copy were not touched.\n"; code != 0 || !strings.Contains(out, want) {
		t.Errorf("home off: %d %q %q, want %q", code, out, errs, want)
	}
	// A preview that fails: the cloud has a file where this computer has the folder.
	if err := os.WriteFile(filepath.Join(cloud, "Pictures"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cl := &api.Client{SocketPath: sock}
	_, err := cl.HomeFolderPreview("t", "Pictures")
	if want := "could not preview switching " + name("Pictures") + " on: "; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("preview: %v, want %q", err, want)
	}
}

func TestUsageWordsOfWindowsAndLinux(t *testing.T) {
	var help bytes.Buffer
	run([]string{"help"}, &help, &help)
	for _, want := range []string{
		"(home: " + onWindows("~/Documents", `%USERPROFILE%\Documents`) + " etc.)",
		"(default " + onWindows("~/.config/cloudferry/config.toml", `%LOCALAPPDATA%\CloudFerry\config\config.toml`) + ").",
	} {
		if !strings.Contains(help.String(), want) {
			t.Errorf("want %q in %q", want, help.String())
		}
	}
}
