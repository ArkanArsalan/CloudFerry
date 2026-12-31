//go:build windows && smoke

// The built app, started as at sign-in, next to the real daemon. CI runs it:
// CF_APP_DIR is a folder with cloudferry-app.exe and cloudferry.exe.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/api"
)

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	procWindowTextW = user32.NewProc("GetWindowTextW")
)

func windowText(h windows.HWND) string {
	var b [512]uint16
	_, _, _ = procWindowTextW.Call(uintptr(h), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return windows.UTF16ToString(b[:])
}

type window struct {
	h     windows.HWND
	pid   uint32
	class string
	title string
}

var found []window

var enum = windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
	if windows.IsWindowVisible(h) {
		w := window{h: h, title: windowText(h)}
		var class [260]uint16
		_, _ = windows.GetClassName(h, &class[0], int32(len(class)))
		w.class = windows.UTF16ToString(class[:])
		_, _ = windows.GetWindowThreadProcessId(h, &w.pid)
		found = append(found, w)
	}
	return 1
})

// visible lists the windows on the screen that match.
func visible(match func(window) bool) []window {
	found = nil
	_ = windows.EnumWindows(enum, nil)
	return slices.DeleteFunc(found, func(w window) bool { return !match(w) })
}

func ofProcess(pid int) []window {
	return visible(func(w window) bool { return w.pid == uint32(pid) })
}

func consoles() []window {
	return visible(func(w window) bool {
		return w.class == "ConsoleWindowClass" || w.class == "CASCADIA_HOSTING_WINDOW_CLASS"
	})
}

var texts []string

var enumText = windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
	texts = append(texts, windowText(h))
	return 1
})

// children are the names of the programs that the process started.
func children(pid int) []string {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snapshot)
	var names []string
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &e); err == nil; err = windows.Process32Next(snapshot, &e) {
		if e.ParentProcessID == uint32(pid) {
			names = append(names, strings.ToLower(windows.UTF16ToString(e.ExeFile[:])))
		}
	}
	return names
}

type running struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func start(t *testing.T, exe string, args ...string) *running {
	t.Helper()
	r := &running{cmd: exec.Command(exe, args...), done: make(chan struct{})}
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = r.cmd.Wait(); close(r.done) }()
	t.Cleanup(r.kill)
	return r
}

func (r *running) kill() { _ = r.cmd.Process.Kill(); <-r.done }

func (r *running) alive() bool {
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

func eventually(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); !ok(); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out after %v waiting for %s", limit, what)
		}
	}
}

// screenshot saves the screen: what the page looks like on Windows is for a
// person to judge, so this never fails the test.
func screenshot(t *testing.T, file string) {
	t.Helper()
	const script = `Add-Type -AssemblyName System.Windows.Forms,System.Drawing
$b = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
$i = New-Object System.Drawing.Bitmap($b.Width, $b.Height)
[System.Drawing.Graphics]::FromImage($i).CopyFromScreen($b.Location, [System.Drawing.Point]::Empty, $b.Size)
$i.Save($env:CF_APP_SHOT)`
	if out, err := exec.Command("powershell", "-NoProfile", "-Command", script).CombinedOutput(); err != nil {
		t.Logf("no screenshot %s: %v %s", file, err, out)
	}
}

func TestSmoke(t *testing.T) {
	dir := os.Getenv("CF_APP_DIR")
	app, daemon := filepath.Join(dir, "cloudferry-app.exe"), filepath.Join(dir, "cloudferry.exe")
	for _, p := range []string{app, daemon} {
		if fi, err := os.Stat(p); !filepath.IsAbs(p) || err != nil || !fi.Mode().IsRegular() {
			t.Fatalf("CF_APP_DIR must be a folder with the two programs: %v", err)
		}
	}
	// Folders of its own: no config, so no pairs and no cloud.
	root, err := os.MkdirTemp("", "cfs")
	if err != nil {
		t.Fatal(err)
	}
	for name, sub := range map[string]string{"APPDATA": "ar", "LOCALAPPDATA": "al", "XDG_CONFIG_HOME": "xc",
		"XDG_STATE_HOME": "xs", "XDG_DATA_HOME": "xd", "XDG_RUNTIME_DIR": "xr"} {
		p := filepath.Join(root, sub)
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(name, p)
	}
	client := &api.Client{SocketPath: api.SocketPath(filepath.Join(root, "xr", "cloudferry"))}
	daemonPID := func() int {
		h, err := client.Health()
		if err != nil {
			return 0
		}
		return h.PID
	}
	stop := func() {
		if out, err := exec.Command(daemon, "service", "stop").CombinedOutput(); err != nil {
			t.Errorf("service stop: %v %s", err, out)
		}
	}
	state := filepath.Join(root, "xs", "cloudferry")
	t.Cleanup(func() {
		stop()
		for _, name := range []string{"app.log", "daemon.log"} {
			b, _ := os.ReadFile(filepath.Join(state, name))
			t.Logf("%s:\n%s", name, b)
		}
		time.Sleep(2 * time.Second) // WebView2 ends after the app
		_ = os.RemoveAll(root)
	})

	consolesBefore := consoles()
	first := start(t, app, "--background")
	eventually(t, 60*time.Second, "the daemon", func() bool { return daemonPID() != 0 })
	pid := daemonPID()
	time.Sleep(20 * time.Second)
	if !first.alive() || daemonPID() != pid {
		t.Fatalf("after 20 s: app runs %v, daemon PID %d (was %d)", first.alive(), daemonPID(), pid)
	}
	if w := ofProcess(first.cmd.Process.Pid); len(w) != 0 {
		t.Errorf("a background start shows windows: %v", w)
	}
	if kids := children(first.cmd.Process.Pid); !slices.Contains(kids, "msedgewebview2.exe") || !slices.Contains(kids, "cloudferry.exe") {
		t.Errorf("the app's programs: %q", kids)
	}
	if fi, err := os.Stat(filepath.Join(root, "xd", "cloudferry", "webview")); err != nil || !fi.IsDir() {
		t.Errorf("no WebView2 folder: %v", err)
	}
	// A second start in the background changes nothing.
	second := start(t, app, "--background")
	eventually(t, 30*time.Second, "the second start to end", func() bool { return !second.alive() })
	time.Sleep(3 * time.Second)
	if w := ofProcess(first.cmd.Process.Pid); len(w) != 0 {
		t.Errorf("a second background start shows windows: %v", w)
	}
	// A second start by the user brings the window.
	third := start(t, app)
	eventually(t, 30*time.Second, "the second start to end", func() bool { return !third.alive() })
	eventually(t, 30*time.Second, "the window", func() bool {
		return slices.ContainsFunc(ofProcess(first.cmd.Process.Pid), func(w window) bool { return w.title == "CloudFerry" })
	})
	// Not only a window: the page in it runs and calls the app.
	eventually(t, 30*time.Second, "the page", func() bool {
		b, _ := os.ReadFile(filepath.Join(state, "app.log"))
		return strings.Contains(string(b), "the window's page runs")
	})
	if shot := os.Getenv("CF_APP_SHOT"); shot != "" {
		time.Sleep(5 * time.Second) // for the page to draw
		screenshot(t, shot)
	}

	// An unexpected end: the app starts the daemon again.
	p, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = p.Release()
	eventually(t, 60*time.Second, "a new daemon", func() bool { n := daemonPID(); return n != 0 && n != pid })
	pid = daemonPID()

	// The app ends (Quit, or an update): the daemon stays, and the next app takes it.
	first.kill()
	time.Sleep(3 * time.Second)
	if daemonPID() != pid {
		t.Fatalf("the daemon ended with the app: PID %d, was %d", daemonPID(), pid)
	}
	again := start(t, app, "--background")
	time.Sleep(10 * time.Second)
	if kids := children(again.cmd.Process.Pid); !again.alive() || daemonPID() != pid || slices.Contains(kids, "cloudferry.exe") {
		t.Errorf("next to a running daemon: app runs %v, PID %d (was %d), programs %q", again.alive(), daemonPID(), pid, kids)
	}
	// Stopped on purpose: it stays off.
	stop()
	time.Sleep(10 * time.Second)
	if n := daemonPID(); n != 0 || !again.alive() {
		t.Errorf("after \"service stop\": app runs %v, daemon PID %d", again.alive(), n)
	}
	if now := consoles(); len(now) > len(consolesBefore) {
		t.Errorf("console windows on the screen: %v, before %v", now, consolesBefore)
	}
	again.kill()

	// Without its daemon the app says so.
	alone := filepath.Join(root, "alone")
	if err := os.Mkdir(alone, 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(app)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(alone, "cloudferry-app.exe"), b, 0o700); err != nil {
		t.Fatal(err)
	}
	lonely := start(t, filepath.Join(alone, "cloudferry-app.exe"), "--background")
	var box []window
	eventually(t, 60*time.Second, "a message", func() bool {
		box = slices.DeleteFunc(ofProcess(lonely.cmd.Process.Pid), func(w window) bool { return w.class != "#32770" })
		return len(box) != 0
	})
	texts = nil
	windows.EnumChildWindows(box[0].h, enumText, nil)
	if said := strings.Join(texts, " "); !strings.Contains(said, "cloudferry.exe is missing") {
		t.Errorf("the message says %q", said)
	}
}

// What File Explorer's menu starts: the real app, cold and next to the one that
// runs, with a daemon of its own whose synced folder is a test folder and whose
// cloud is a folder too. It also shows that the app does not keep the folder it
// was started in.
func TestSmokeMenuActions(t *testing.T) {
	dir := os.Getenv("CF_APP_DIR")
	app, daemon := filepath.Join(dir, "cloudferry-app.exe"), filepath.Join(dir, "cloudferry.exe")
	rclone, err := exec.LookPath("rclone")
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp("", "cfm")
	if err != nil {
		t.Fatal(err)
	}
	local, clicked := filepath.Join(root, "L"), filepath.Join(root, "clicked")
	for _, d := range []string{local, clicked, filepath.Join(root, "R", "C"), filepath.Join(root, "h"), filepath.Join(root, "xc", "cloudferry")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	inside, outside := filepath.Join(local, "f.txt"), filepath.Join(clicked, "f.txt")
	rc := filepath.Join(root, "rc.conf")
	for path, content := range map[string]string{
		inside: "in", outside: "out",
		rc: fmt.Sprintf("[testremote]\ntype = alias\nremote = %s\n", filepath.Join(root, "R")),
		filepath.Join(root, "xc", "cloudferry", "config.toml"): fmt.Sprintf("[daemon]\nrclone_config = %q\nrclone_path = %q\nnotifications = false\n\n"+
			"[[pair]]\nname = \"t\"\nlocal = %q\nprovider = \"icloud\"\nremote = \"testremote\"\nremote_path = \"C\"\n", rc, rclone, local),
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// SAFETY GUARD: the private config lists exactly testremote:.
	if out, err := exec.Command(rclone, "--config", rc, "listremotes").Output(); err != nil || strings.TrimSpace(string(out)) != "testremote:" {
		t.Fatalf("SAFETY: listremotes = %q, %v", out, err)
	}
	for name, sub := range map[string]string{"USERPROFILE": "h", "APPDATA": "ar", "LOCALAPPDATA": "al",
		"XDG_CONFIG_HOME": "xc", "XDG_STATE_HOME": "xs", "XDG_DATA_HOME": "xd", "XDG_RUNTIME_DIR": "xr"} {
		t.Setenv(name, filepath.Join(root, sub))
	}
	cli := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(daemon, args...).CombinedOutput(); err != nil {
			t.Fatalf("cloudferry %v: %v %s", args, err, out)
		}
	}
	state := filepath.Join(root, "xs", "cloudferry")
	t.Cleanup(func() {
		if out, err := exec.Command(daemon, "service", "stop").CombinedOutput(); err != nil {
			t.Errorf("service stop: %v %s", err, out)
		}
		for _, name := range []string{"app.log", "daemon.log"} {
			b, _ := os.ReadFile(filepath.Join(state, name))
			t.Logf("%s:\n%s", name, b)
		}
		time.Sleep(2 * time.Second)
		_ = os.RemoveAll(root)
	})
	cli("link", "--yes", "t")

	client := &api.Client{SocketPath: api.SocketPath(filepath.Join(root, "xr", "cloudferry"))}
	paused := func(want bool) func() bool {
		return func() bool { p, err := client.Pair("t"); return err == nil && p.Paused == want }
	}
	// As Explorer does: the app starts in the folder of what was clicked.
	startIn := func(folder string, args ...string) *running {
		t.Helper()
		r := &running{cmd: exec.Command(app, args...), done: make(chan struct{})}
		r.cmd.Dir = folder
		if err := r.cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { _ = r.cmd.Wait(); close(r.done) }()
		t.Cleanup(r.kill)
		return r
	}
	action := func(name, path string) []string { return []string{"--action", name, "--path", path} }
	handOver := func(name, path string) {
		t.Helper()
		r := startIn(filepath.Dir(path), action(name, path)...)
		eventually(t, 30*time.Second, "the second start to end", func() bool { return !r.alive() })
	}
	windowOf := func(r *running) func() bool {
		return func() bool {
			return slices.ContainsFunc(ofProcess(r.cmd.Process.Pid), func(w window) bool { return w.title == "CloudFerry" })
		}
	}

	// Cold: nothing runs, the app starts the daemon and pauses; no window.
	cwd := filepath.Join(root, "opened")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	first := startIn(cwd, action("pause", inside)...)
	eventually(t, 60*time.Second, "the pause of a cold start", paused(true))
	time.Sleep(5 * time.Second) // for WebView2 to have started
	if w := ofProcess(first.cmd.Process.Pid); len(w) != 0 {
		t.Errorf("a cold pause shows windows: %v", w)
	}
	// The folder it was started in is free: neither the app nor WebView2 sits in it.
	if err := os.Rename(cwd, cwd+" renamed"); err != nil {
		t.Errorf("the folder the app was started in cannot be renamed: %v", err)
	}
	// Handed to the app that runs.
	handOver("pause", inside)
	eventually(t, 30*time.Second, "the resume", paused(false))
	handOver("pause", outside)
	time.Sleep(5 * time.Second)
	if w := ofProcess(first.cmd.Process.Pid); len(w) != 0 || !paused(false)() {
		t.Errorf("a path outside did something: windows %v", w)
	}
	handOver("conflicts", inside)
	eventually(t, 30*time.Second, "the window", windowOf(first))
	first.kill()
	time.Sleep(3 * time.Second)

	// Cold, with the daemon still running: outside does nothing, conflicts shows
	// the window.
	lone := startIn(clicked, action("pause", outside)...)
	time.Sleep(10 * time.Second)
	if w := ofProcess(lone.cmd.Process.Pid); !lone.alive() || len(w) != 0 || !paused(false)() {
		t.Errorf("a cold start for a path outside: runs %v, windows %v", lone.alive(), w)
	}
	lone.kill()
	time.Sleep(3 * time.Second)
	again := startIn(clicked, action("conflicts", inside)...)
	eventually(t, 30*time.Second, "the window of a cold start", windowOf(again))
}
