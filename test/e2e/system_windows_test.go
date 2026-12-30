//go:build windows

package e2e

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
	cfwindows "github.com/ArkanArsalan/CloudFerry/internal/platform/windows"
)

// serviceStop runs "cloudferry service stop" (it takes no --config).
func (e *testEnv) serviceStop() (int, string) {
	cmd := exec.Command(binPath, "service", "stop")
	cmd.Env, cmd.Dir = e.environ, e.root
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), string(out)
	}
	if err != nil {
		return -1, err.Error()
	}
	return 0, string(out)
}

// ended is whether the daemon's process is over, and how it ended.
func (d *daemon) ended() {
	d.e.t.Helper()
	select {
	case err := <-d.done:
		if err != nil {
			d.e.t.Fatalf("daemon did not exit 0: %v\n%s", err, d.out.String())
		}
	case <-time.After(2 * time.Second):
		d.e.t.Fatal("\"service stop\" returned while the daemon still ran")
	}
}

// "service stop" ends the daemon during a sync, rclone first and gently, and
// the next start carries on without a new first link.
func TestWindowsServiceStopDuringSync(t *testing.T) {
	e := env(t)
	e.useWrapper()
	put(t, e.local, "base.txt", "base")
	e.link()
	linkResyncs := e.resyncs()
	if code, out := e.serviceStop(); code != 0 {
		t.Fatalf("stop without a daemon: %d %s", code, out)
	}
	d := e.startDaemon()
	waitFor(t, 20*time.Second, "startup sync", func() bool { return len(e.calls()) > linkResyncs })
	time.Sleep(1500 * time.Millisecond)

	e.setMode("slow", "")
	want := map[string]string{"base.txt": "base"}
	n := len(e.calls())
	for i := range 3 {
		l, c := fmt.Sprintf("local%d.bin", i), fmt.Sprintf("cloud%d.bin", i)
		put(t, e.local, l, bulk(200_000)+l)
		put(t, e.cloud, c, bulk(200_000)+c)
		want[l], want[c] = bulk(200_000)+l, bulk(200_000)+c
	}
	mustCF(t, e, "sync", "t")
	e.waitSlowBisync(n)
	if len(files(t, e.cloud)) == len(want) && len(files(t, e.local)) == len(want) {
		t.Fatal("precondition: the sync already finished, so the stop would not be mid-sync")
	}

	start := time.Now()
	code, out := e.serviceStop()
	if code != 0 {
		t.Fatalf("stop during a sync: %d %s\n%s", code, out, d.out.String())
	}
	t.Logf("stopped after %v", time.Since(start))
	d.ended()
	if !strings.Contains(d.out.String(), "msg=stopped") || strings.Contains(d.out.String(), "rclone was killed") {
		t.Fatalf("not a clean stop:\n%s", d.out.String())
	}

	e.setMode("", "")
	d2 := e.startDaemon()
	mustCF(t, e, "sync", "t")
	e.convergedTo(90*time.Second, want)
	if got := e.resyncs(); got != linkResyncs {
		t.Fatalf("%d resyncs after the stop, want %d", got, linkResyncs)
	}
	if code, out := e.serviceStop(); code != 0 {
		t.Fatalf("stop: %d %s", code, out)
	}
	d2.ended()
}

// One stop is enough while the daemon starts: here it is held in the reading
// of its config, which comes from a pipe that the test writes later.
func TestWindowsServiceStopWhileStarting(t *testing.T) {
	e := env(t)
	name := fmt.Sprintf(`\\.\pipe\cloudferry-e2e-%d-%d`, os.Getpid(), time.Now().UnixNano())
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	pipe, err := windows.CreateNamedPipe(wide, windows.PIPE_ACCESS_OUTBOUND, windows.PIPE_TYPE_BYTE|windows.PIPE_WAIT, 1, 4096, 4096, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	closePipe := sync.OnceFunc(func() { _ = windows.CloseHandle(pipe) })
	t.Cleanup(closePipe)

	d := &daemon{e: e, done: make(chan error, 1)}
	d.cmd = exec.Command(binPath, "run", "--config", name)
	d.cmd.Env, d.cmd.Dir, d.cmd.SysProcAttr = e.environ, e.root, daemonAttr()
	d.cmd.Stdout, d.cmd.Stderr = &d.out, &d.out
	if err := d.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { d.done <- d.cmd.Wait() }()
	t.Cleanup(func() { _ = d.cmd.Process.Kill() })
	reading := make(chan error, 1)
	go func() { reading <- windows.ConnectNamedPipe(pipe, nil) }()
	select {
	case err := <-reading:
		if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the daemon did not open its config")
	}

	stopped := make(chan string, 1)
	go func() {
		code, out := e.serviceStop()
		stopped <- fmt.Sprintf("%d %s", code, out)
	}()
	select {
	case s := <-stopped:
		t.Fatalf("\"service stop\" answered while the daemon was starting: %s", s)
	case <-time.After(2 * time.Second):
	}
	var n uint32
	if err := windows.WriteFile(pipe, fmt.Appendf(nil, "[daemon]\nrclone_config = %q\n", e.rc), &n, nil); err != nil {
		t.Fatal(err)
	}
	if err := windows.FlushFileBuffers(pipe); err != nil {
		t.Fatal(err)
	}
	closePipe()
	select {
	case s := <-stopped:
		if !strings.HasPrefix(s, "0 CloudFerry has stopped.") {
			t.Fatalf("stop: %s\n%s", s, d.out.String())
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the stop did not return")
	}
	d.ended()
}

// rclone reads the key of its config from Windows Credential Manager through
// the real program, installed below a path with a space and an umlaut.
func TestWindowsKeyFromCredentialManager(t *testing.T) {
	e := env(t)
	dir := filepath.Join(e.root, "Jörg Müller")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "cloudferry.exe")
	copyFile(t, binPath, exe)

	ctx := context.Background()
	store := cfwindows.Credentials{}
	name := rclonecmd.KeyNameFor(e.rc) // e.rc is new in every run
	t.Cleanup(func() { _ = store.Delete(ctx, name) })
	crypt := rclonecmd.ConfigCrypt{RclonePath: rclonePath, Config: e.rc, Store: store,
		PassCmd: rclonecmd.PasswordCommand(exe, "internal", "rclone-config-pass", "--rclone-config", e.rc)}
	if st, err := crypt.Ensure(ctx); st != rclonecmd.Encrypted {
		t.Fatalf("Ensure = %v, %v", st, err)
	}
	listRemotes := func() (string, error) {
		cmd := exec.Command(rclonePath, "--config", e.rc, "--password-command", crypt.PassCmd, "--ask-password=false", "listremotes")
		cmd.Env = e.environ
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := listRemotes(); err != nil || strings.TrimSpace(out) != "testremote:" {
		t.Fatalf("listremotes: %v %s", err, out)
	}
	if err := store.Delete(ctx, name); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, name); !errors.Is(err, platform.ErrSecretNotFound) {
		t.Fatal(err)
	}
	// Without the key the program checks that the store works by writing the
	// entry "keyring-probe", a name it cannot be told to change. A PC that has
	// one has its own CloudFerry: then nothing is written there.
	const probe = "keyring-probe"
	if _, err := store.Get(ctx, probe); !errors.Is(err, platform.ErrSecretNotFound) {
		t.Logf("not run without the key: this PC has a %s entry of its own (%v)", probe, err)
		return
	}
	t.Cleanup(func() { _ = store.Delete(ctx, probe) }) // made by this test
	if out, err := listRemotes(); err == nil || !strings.Contains(out, "rclone config key missing") {
		t.Fatalf("without the key: %v %s", err, out)
	}
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatal(err)
	}
}
