package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

// rcloneToStop is an rclone that waits for the sign-in in the browser. Asked to
// stop, it says so in the file "stopped" next to it and ends.
func rcloneToStop() {
	dir := filepath.Dir(os.Args[0])
	stop := os.Signal(syscall.SIGTERM)
	if runtime.GOOS == "windows" { // Ctrl+Break arrives as os.Interrupt
		stop = os.Interrupt
	}
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, stop)
	if os.WriteFile(filepath.Join(dir, "ready"), []byte("1"), 0o600) != nil {
		os.Exit(2)
	}
	select {
	case <-ch:
		_ = os.WriteFile(filepath.Join(dir, "stopped"), []byte("1"), 0o600)
	case <-time.After(30 * time.Second):
		os.Exit(3)
	}
}

// A cancelled sign-in asks rclone to stop, so that it can close its web server,
// instead of killing it.
func TestBrowserSignInStopsGently(t *testing.T) {
	dir := t.TempDir()
	o := loginOpts{Rclone: testutil.SelfAs(t, dir, "rclone-stop"), Config: filepath.Join(dir, "rc.conf")}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		defer cancel()
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
				return
			}
		}
	}()
	if _, err := o.browserStep(ctx, "onedrive", func(string) {}, "config", "create"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "stopped")); err != nil {
		t.Error("rclone was not asked to stop")
	}
}
