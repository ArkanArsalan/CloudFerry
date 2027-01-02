package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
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

// What the app and the notifications say must be something a Windows user can
// follow: no "cloudferry" on the PATH and no Unix command.
func TestRemedyWordsOfWindowsAndLinux(t *testing.T) {
	const exe = `& "$env:LOCALAPPDATA\Programs\CloudFerry\cloudferry.exe"`
	same := func(got, linux, windows string) {
		t.Helper()
		if want := onWindows(linux, windows); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	gone := filepath.Join(t.TempDir(), "no")
	_, probs := (&app{}).checkPair(config.Pair{Local: gone})
	same(strings.Join(probs, ";"),
		"the local folder "+gone+" does not exist: create it first (for example \"mkdir -p "+gone+"\")",
		"the local folder "+gone+" does not exist: create it first (for example in File Explorer)")
	same(authHelp(config.Pair{Name: "p", OwnRemote: true}),
		`Open CloudFerry and choose "Sign in again" (or run "cloudferry login p").`,
		`Open CloudFerry and choose "Sign in again".`)
	same(homeModeLinkMsg("p"),
		"pair \"p\" syncs your home folder; use `cloudferry folders home on p <folder>`",
		`pair "p" syncs your home folder; switch its folders on in the CloudFerry app`)

	state := filepath.Join(t.TempDir(), "state", "p.json")
	if err := os.MkdirAll(filepath.Dir(state), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := readState(state)
	if want := onWindows(`(rename them, do not delete), then run "cloudferry link p": the link compares`,
		"(rename them, do not delete), then type in PowerShell: "+exe+" link p. The link compares"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%v, want %q", err, want)
	}

	var stderr bytes.Buffer
	newTestEnv(t)
	loadSetup("status", filepath.Join(t.TempDir(), "none.toml"), &stderr)
	if want := "  local       = " + onWindows(`"~/Fedora Link"`, `'~\Fedora Link'`) + "\n"; !strings.Contains(stderr.String(), want) {
		t.Errorf("%q, want %q", stderr.String(), want)
	}

	r, f, c := newRules()
	r.onStatus("p", syncer.Status{State: syncer.StateBlocked, Outcome: engine.DeleteGuard.String(), WouldDelete: []string{"a"}})
	r.onStatus("q", syncer.Status{State: syncer.StateAuthRequired})
	r.checkAuthAge("s", "icloud", c.t.Add(-26*24*time.Hour), syncer.Status{State: syncer.StateIdle})
	a := &app{setup: &setup{cfg: &config.Config{Pairs: []config.Pair{{Name: "t", Provider: "icloud"}}}, env: config.Env{Dirs: config.Dirs{State: t.TempDir()}}}}
	pp := a.paths("t")
	if err := os.MkdirAll(filepath.Dir(pp.State), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeState(pp.State, pairState{CloudMove: &cloudMove{Old: "a", New: "b"}}); err != nil {
		t.Fatal(err)
	}
	if want, err := "restart CloudFerry"+onWindows("", " (sign out of Windows and in again)")+" to finish it", (homeGuard{a: a}).check(pp.WorkDir); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%v, want %q", err, want)
	}

	sent := strings.Join(f.sent, "\n")
	for _, want := range []string{
		onWindows("If that is intended, run `cloudferry sync --confirm-deletes p`.", "If that is intended, open CloudFerry to review and confirm it."),
		onWindows("nothing was deleted. See `cloudferry status q`.", "nothing was deleted. Open CloudFerry to see what to do."),
		onWindows("Run `cloudferry login s` to renew it.", "Open CloudFerry to see what to do."),
	} {
		if !strings.Contains(sent, want) {
			t.Errorf("want %q in %q", want, sent)
		}
	}
}
