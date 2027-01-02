package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	cfwindows "github.com/ArkanArsalan/CloudFerry/internal/platform/windows"
)

func TestWindowsSignInEnvironment(t *testing.T) {
	keep := []string{`SystemRoot=C:\Windows`, `UserProfile=C:\Users\a`, `APPDATA=a`, `LOCALAPPDATA=l`, `TEMP=t`, `Tmp=t`, `Path=p`}
	got := loginEnv(append(slices.Clone(keep), "RCLONE_CONFIG=x", "rclone_config_pass=y", "OTHER=1"))
	if !slices.Equal(got, keep) {
		t.Fatalf("loginEnv = %v, want %v", got, keep)
	}
}

// Windows has no systemd and no keyring.
func TestWindowsTexts(t *testing.T) {
	var out bytes.Buffer
	run([]string{"help"}, &out, &out)
	run([]string{"service", "--help"}, &out, &out)
	run([]string{"integration", "--help"}, &out, &out)
	for _, s := range []string{textEncrypted, textNotEncrypted, textKeyStored, textKeyMissing, textKeyLocked, textKeyUnknown,
		textInstalled("x"), textLinkFirst, textLogs, textUninstalled, textRefreshNothing, textRefreshed("x"), textStopToEmpty,
		textIntegrationName, textIntegrationInstalled, textIntegrationRemoved,
		unlockThenCheck, keyMissingText, keyringLockedText, textCannotOpenConfig,
		rclonecmd.KeyMissingMessage, rclonecmd.KeyUnavailableMessage} {
		out.WriteString(s + "\n")
	}
	// The daemon writes the menu again, and the text says so.
	if !strings.Contains(textIntegrationRemoved, "adds them again") {
		t.Errorf("after uninstall: %q", textIntegrationRemoved)
	}
	for _, word := range []string{"Nautilus", "nautilus", "systemd", "systemctl", "journalctl", "keyring is", "your keyring", "Secret Service", "log in to"} {
		if strings.Contains(out.String(), word) {
			t.Errorf("%q in the Windows texts:\n%s", word, out.String())
		}
	}
	if !strings.Contains(out.String(), "service stop") || !strings.Contains(textKeyStored, "Windows Credential Manager") {
		t.Errorf("texts:\n%s", out.String())
	}
	// Quit in the tray leaves the daemon running, so it has to be stopped.
	if !strings.Contains(textLinkFirst, `"cloudferry service stop", then open CloudFerry`) {
		t.Errorf("link hint: %s", textLinkFirst)
	}
	for _, s := range []string{logKeyNotCopied, logNotEncrypted, logKeyMissing, unmanagedNote,
		keyMissingText, keyringLockedText, unlockThenCheck, textNotEncrypted, textKeyLocked, textCannotOpenConfig} {
		if strings.Contains(strings.ToLower(s), "keyring") || strings.Contains(s, "background service") {
			t.Errorf("Linux words on Windows: %s", s)
		}
	}
}

// stopEnv points this process and its children at a temporary CloudFerry.
func stopEnv(t *testing.T) (runtime string) {
	t.Helper()
	root, err := os.MkdirTemp("", "cfs") // short: the socket path is limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	runtime = filepath.Join(root, "r")
	for name, v := range map[string]string{"USERPROFILE": root, "LOCALAPPDATA": root, "XDG_RUNTIME_DIR": runtime,
		"XDG_CONFIG_HOME": "", "XDG_STATE_HOME": "", "XDG_DATA_HOME": ""} {
		t.Setenv(name, v)
	}
	return filepath.Join(runtime, "cloudferry")
}

// TestWindowsStopHelper is the daemon of the stop tests; without CF_STOP_DIR it
// does nothing.
func TestWindowsStopHelper(t *testing.T) {
	dir := os.Getenv("CF_STOP_DIR")
	if dir == "" {
		return
	}
	ctx, cancel := stopContext(context.Background())
	defer cancel()
	release, err := markDaemon(dir)
	if err != nil {
		os.Exit(2)
	}
	defer release()
	fmt.Println("ready")
	if os.Getenv("CF_STOP_HANG") != "" {
		time.Sleep(time.Minute)
	}
	<-ctx.Done()
	time.Sleep(time.Second) // a sync that still has to stop
	if err := os.WriteFile(filepath.Join(dir, "ended"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func startStopHelper(t *testing.T, dir string, env ...string) (*exec.Cmd, <-chan error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsStopHelper$")
	cmd.Env = append(append(os.Environ(), "CF_STOP_DIR="+dir), env...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line, _ := bufio.NewReader(out).ReadString('\n'); strings.TrimSpace(line) != "ready" {
		t.Fatalf("helper said %q", line)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return cmd, done
}

func serviceStopRun() (int, string) {
	var out, errb bytes.Buffer
	code := run([]string{"service", "stop"}, &out, &errb)
	return code, out.String() + errb.String()
}

func TestWindowsServiceStop(t *testing.T) {
	dir := stopEnv(t)
	if code, out := serviceStopRun(); code != 0 || !strings.Contains(out, "not running") {
		t.Fatalf("no daemon: %d %q", code, out)
	}
	cmd, done := startStopHelper(t, dir)
	var st bytes.Buffer
	serviceRunning(&st)
	if want := fmt.Sprintf("PID %d", cmd.Process.Pid); !strings.Contains(st.String(), want) {
		t.Fatalf("status %q, want %s", st.String(), want)
	}
	second := make(chan string, 1)
	go func() {
		code, out := serviceStopRun()
		second <- fmt.Sprint(code, out)
	}()
	code, out := serviceStopRun()
	if code != 0 {
		t.Fatalf("stop: %d %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "ended")); err != nil || pidAlive(cmd.Process.Pid) {
		t.Fatalf("stop returned before the daemon had ended: %v", err)
	}
	if s := <-second; !strings.HasPrefix(s, "0") {
		t.Fatalf("second stop: %s", s)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("helper not reaped")
	}
	if code, out := serviceStopRun(); code != 0 || !strings.Contains(out, "not running") {
		t.Fatalf("after the stop: %d %q", code, out)
	}
}

func TestWindowsServiceStopFails(t *testing.T) {
	if stopWait <= rclonecmd.DefaultStopTimeout {
		t.Fatalf("stop waits %v, rclone gets %v", stopWait, rclonecmd.DefaultStopTimeout)
	}
	cmd, _ := startStopHelper(t, stopEnv(t), "CF_STOP_HANG=1")
	if err := stopProcess(cmd.Process.Pid, 300*time.Millisecond); err == nil || !strings.Contains(err.Error(), "did not stop") {
		t.Fatalf("a daemon that does not end: %v", err)
	}
	// A process without the event is never reported as stopped.
	other := exec.Command("cmd", "/c", "pause")
	if _, err := other.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Process.Kill(); _ = other.Wait() })
	if err := stopProcess(other.Process.Pid, time.Second); err == nil {
		t.Fatal("a process without a stop event was reported as stopped")
	}
}

// "service uninstall" must stay: a daemon start writes the entry again unless
// the saved choice is off.
func TestWindowsServiceUninstallStaysOff(t *testing.T) {
	stopEnv(t)
	dir := t.TempDir()
	for _, n := range []string{"cloudferry.exe", "cloudferry-app.exe"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// A registry key of this test only: the real Run value is never touched.
	base := fmt.Sprintf(`Software\CloudFerry-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() {
		for _, sub := range []string{`\Run`, `\Explorer\StartupApproved\Run`, `\Explorer\StartupApproved`, `\Explorer`, ""} {
			_ = registry.DeleteKey(registry.CURRENT_USER, base+sub)
		}
	})
	daemon := filepath.Join(dir, "cloudferry.exe")
	svc := &cfwindows.Service{Root: registry.CURRENT_USER, Base: base, InstallDir: dir,
		Self: func() (string, error) { return daemon, nil }}
	oldService, oldExe := newService, executablePath
	newService = func() (serviceOps, error) { return svc, nil }
	executablePath = func() (string, error) { return daemon, nil }
	t.Cleanup(func() { newService, executablePath = oldService, oldExe })

	env, _, err := platformEnv()
	if err != nil {
		t.Fatal(err)
	}
	daemonStart := func(want bool) {
		t.Helper()
		sw := newStartupSwitch(env.Dirs.State, slog.Default())
		if err := sw.applySaved(); err != nil {
			t.Fatal(err)
		}
		if on, err := svc.IsEnabled(); err != nil || on != want || sw.get().StartAtLogin != want {
			t.Fatalf("after a daemon start: entry %v (%v), choice %v; want %v", on, err, sw.get().StartAtLogin, want)
		}
	}
	command := func(name string, code int) string {
		t.Helper()
		var out, errb bytes.Buffer
		if got := run([]string{"service", name}, &out, &errb); got != code {
			t.Fatalf("service %s: exit %d, want %d: %s%s", name, got, code, out.String(), errb.String())
		}
		return errb.String()
	}

	daemonStart(true)
	command("uninstall", 0)
	daemonStart(false)
	command("install", 0)
	daemonStart(true)

	// The choice cannot be saved: the state folder is a file.
	if err := os.RemoveAll(env.Dirs.State); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(env.Dirs.State), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(env.Dirs.State, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if msg := command("uninstall", 1); !strings.Contains(msg, "switches it on again") {
		t.Fatalf("stderr %q", msg)
	}
}

// Without the mark or the event "service stop" cannot reach the daemon: that
// is said once. A second daemon, which ends at the socket, says nothing.
func TestWindowsStopWarnings(t *testing.T) {
	var out bytes.Buffer
	logger, writer, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() { slog.SetDefault(logger); log.SetOutput(writer); log.SetFlags(flags) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	warned := func(what string, want int) {
		t.Helper()
		if got := strings.Count(out.String(), "level=WARN"); got != want || (want > 0 && !strings.Contains(out.String(), "service stop")) {
			t.Fatalf("%s: %d warnings, want %d:\n%s", what, got, want, out.String())
		}
		out.Reset()
	}

	dir := t.TempDir()
	release, err := markDaemon(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, cancel := stopContext(context.Background())
	cancel()
	warned("all works", 0)

	if _, err := markDaemon(dir); err == nil { // another daemon holds the mark
		t.Fatal("a held mark was taken again")
	}
	warned("mark held", 0)
	release()

	file := filepath.Join(dir, "file") // no runtime folder can be made here
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if r, err := markDaemon(file); err != nil {
		t.Fatalf("a mark that cannot be made must not stop the daemon: %v", err)
	} else {
		r()
	}
	warned("mark cannot be made", 1)

	// Something else has the name of the event.
	other, err := windows.CreateMutex(nil, false, stopEvent(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(other)
	_, cancel = stopContext(context.Background())
	cancel()
	warned("no event", 1)
}

// The text the app shows for a locked key: the server sends Error() as the
// message.
func TestWindowsLockedKeyText(t *testing.T) {
	err := (&daemonBackend{}).signInError(&pairDaemon{}, engine.AuthFailure(engine.KeyUnavailable, "x"))
	if !errors.Is(err, api.ErrKeyringLocked) || err.Error() != keyringLockedText {
		t.Fatalf("err %v", err)
	}
}
