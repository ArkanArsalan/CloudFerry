package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// M-0.1 QA, systemd contract: the unit has TimeoutStopSec=45. When rclone
// ignores SIGTERM, `run` must still return before 45 s (runner budget 35 s),
// otherwise systemd SIGKILLs everything mid-sync. Takes about 36 s; skipped
// with -short. rclone here is a wrapper: bisync ignores SIGTERM, everything
// else goes to the real rclone with the private config.
func TestM01DaemonStopsWithinSystemdTimeoutWhenRcloneIgnoresSIGTERM(t *testing.T) {
	if testing.Short() {
		t.Skip("takes about 36 s")
	}
	e := newTestEnv(t)
	e.linked(t)
	real, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("no rclone")
	}
	flag := filepath.Join(e.root, "bisync-started")
	wrapper := filepath.Join(e.root, "rclone-wrapper.sh")
	script := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = bisync ]; then\n  : > %q\n  trap '' TERM\n  exec sleep 300\nfi\nexec %q \"$@\"\n", flag, real)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("[daemon]\nrclone_config = %q\nrclone_path = %q\n\n[[pair]]\nname = \"t\"\nlocal = %q\nprovider = \"icloud\"\nremote = \"testremote\"\nremote_path = \"CF\"\ndebounce = \"1s\"\nmax_wait = \"2s\"\n", e.rc, wrapper, e.local)
	if err := os.WriteFile(e.cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var logs lockedBuf
	done := make(chan int, 1)
	go func() { done <- runDaemon(ctx, []string{"--config", e.cfg}, &logs, &logs) }()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(flag); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the fake bisync never started; log:\n%s", logs.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	start := time.Now()
	cancel()
	select {
	case <-done:
		if d := time.Since(start); d > 44*time.Second {
			t.Errorf("run took %v to stop; systemd gives 45 s", d)
		} else {
			t.Logf("stopped after %v", d)
		}
	case <-time.After(50 * time.Second):
		t.Fatal("run did not stop within 50 s")
	}
}
