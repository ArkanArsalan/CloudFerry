package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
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
	for _, s := range []string{textEncrypted, textNotEncrypted, textKeyStored, textKeyMissing, textKeyLocked, textKeyUnknown,
		textInstalled("x"), textLinkFirst, textLogs, textUninstalled, textRefreshNothing, textRefreshed("x"), textStopToEmpty,
		unlockThenCheck, keyMissingText, keyringLockedText, textCannotOpenConfig,
		rclonecmd.KeyMissingMessage, rclonecmd.KeyUnavailableMessage} {
		out.WriteString(s + "\n")
	}
	for _, word := range []string{"systemd", "systemctl", "journalctl", "keyring is", "your keyring", "Secret Service", "log in to"} {
		if strings.Contains(out.String(), word) {
			t.Errorf("%q in the Windows texts:\n%s", word, out.String())
		}
	}
	if !strings.Contains(out.String(), "service stop") || !strings.Contains(textKeyStored, "Windows Credential Manager") {
		t.Errorf("texts:\n%s", out.String())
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
	release := markDaemon(dir)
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
