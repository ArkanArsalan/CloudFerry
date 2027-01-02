package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// startSleeper starts an unrelated process (started by this test, so it is
// safe to signal) and reports when it exits.
func startSleeper(t *testing.T) (pid int, exited <-chan struct{}) {
	t.Helper()
	sleep := []string{"sleep", ""}
	cmd := exec.Command(fakeProgram(t, t.TempDir(), "sleeper", fakeSpec{Kind: "script", Steps: [][]string{sleep, sleep, sleep, sleep}}))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ch := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ch) }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return cmd.Process.Pid, ch
}

// A crash leaves a PID in the lock file but no flock. The PID may belong to
// an unrelated process by now: sync must never signal it, and status must
// not claim a daemon is running.
func TestStalePIDFileIsNeverSignalled(t *testing.T) {
	e := newTestEnv(t)
	e.linked(t)
	pid, exited := startSleeper(t)
	lp := lockPath(filepath.Join(e.root, "xr", "cloudferry"), "t")
	if err := os.WriteFile(lp, []byte(strconv.Itoa(pid)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.put(t, e.local, "after-crash.txt", "x")
	code, out, errs := e.cf("sync", "t")
	if code != 0 || !strings.Contains(out, "is in sync") {
		t.Errorf("sync with a stale lock file: code=%d out=%q err=%q", code, out, errs)
	}
	select {
	case <-exited:
		t.Fatal("DEFECT: sync signalled an unrelated process named in a stale lock file")
	case <-time.After(300 * time.Millisecond):
	}
	// sync truncates the file on release; write the stale PID again for status.
	if err := os.WriteFile(lp, []byte(strconv.Itoa(pid)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, out, _ := e.cf("status"); strings.Contains(out, "daemon running") {
		t.Errorf("status reports a daemon from a stale PID (no flock is held):\n%s", out)
	}
}

// Answering "n" (or EOF) must leave the pair unlinked and delete nothing; the
// message must not claim that nothing changed, because the preview already
// wrote the marker file locally and in the cloud.
func TestLinkDeclinedIsHonest(t *testing.T) {
	for name, input := range map[string]string{"n": "n\n", "empty": "\n", "closed": ""} {
		t.Run(name, func(t *testing.T) {
			e := newTestEnv(t)
			e.needRclone(t)
			e.put(t, e.local, "a.txt", "aaa")
			old := stdin
			stdin = strings.NewReader(input)
			defer func() { stdin = old }()
			code, out, _ := e.cf("link", "t")
			if code == 0 {
				t.Fatalf("declined link must not exit 0; out=%q", out)
			}
			if st, _ := readState(e.statePath()); st.Linked {
				t.Fatal("pair was linked although the user declined")
			}
			if _, err := os.Stat(filepath.Join(e.local, "a.txt")); err != nil {
				t.Fatalf("local file lost: %v", err)
			}
			_, errLocal := os.Stat(filepath.Join(e.local, ".cloudferry-marker"))
			if errLocal == nil && strings.Contains(out, "Nothing was changed in your files") {
				t.Errorf("DEFECT: message says nothing changed but a marker file was written to the local folder and the cloud:\n%s", out)
			}
		})
	}
}

// The local folder disappears while the daemon runs (unmounted, deleted).
// Nothing may be deleted in the cloud, and the daemon must still stop cleanly.
func TestLocalFolderRemovedWhileRunningDeletesNothing(t *testing.T) {
	e := newTestEnv(t)
	e.linked(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var logs lockedBuf
	done := make(chan int, 1)
	go func() { done <- runDaemon(ctx, []string{"--config", e.cfg}, &logs, &logs) }()
	time.Sleep(2 * time.Second)
	if err := os.RemoveAll(e.local); err != nil {
		t.Fatal(err)
	}
	// Also try the "recreated empty" variant: an empty folder without the marker.
	time.Sleep(1 * time.Second)
	if err := os.MkdirAll(e.local, 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(8 * time.Second)
	for _, f := range []string{"a.txt", "b.txt", "c.txt"} {
		if _, err := os.Stat(filepath.Join(e.remote, "CF", f)); err != nil {
			t.Errorf("DEFECT: cloud file %s lost after the local folder vanished: %v\nlog:\n%s", f, err, logs.String())
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("daemon did not stop")
	}
}
