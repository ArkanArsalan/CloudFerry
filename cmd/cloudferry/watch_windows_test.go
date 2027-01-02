package main

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// A pair folder that cannot be opened is not synced, and the daemon says so: it
// must not look like a folder where nothing changes. The daemon refuses it at
// its check for mounts inside the folder, so this test does not reach the
// watcher.
func TestWindowsDaemonRefusesAFolderItCannotOpen(t *testing.T) {
	e := newTestEnv(t)
	// The test folder is too long a place for the daemon's socket.
	run, err := os.MkdirTemp("", "cf")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(run) })
	t.Setenv("XDG_RUNTIME_DIR", run)
	// "Synchronize" denied to everyone (S-1-1-0): the folder is there, but
	// cannot be opened.
	icacls := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("icacls", append([]string{e.local}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("icacls: %v: %s", err, out)
		}
	}
	icacls("/deny", "*S-1-1-0:(S)")
	t.Cleanup(func() { icacls("/remove:d", "*S-1-1-0") })
	var logs lockedBuf
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	code := runDaemon(ctx, []string{"--config", e.cfg}, &logs, &logs)
	out := logs.String()
	t.Log(out)
	if code != 1 || !strings.Contains(out, "pair skipped") || !strings.Contains(out, "cannot read the mount table") || !strings.Contains(out, "no pair can run") {
		t.Errorf("run = %d, want the pair refused; output:\n%s", code, out)
	}
}
