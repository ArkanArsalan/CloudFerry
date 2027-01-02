package main

import (
	"context"
	"os"
	"testing"
	"time"
)

// A daemon that finds another one holding the daemon lock ends before it takes
// a pair lock: holding one, even for a moment, would make the first daemon skip
// that pair.
func TestWindowsSecondDaemonEndsBeforeAPairLock(t *testing.T) {
	e := newTestEnv(t)
	env, _, err := platformEnv()
	if err != nil {
		t.Fatal(err)
	}
	first, err := lockPair(env.Dirs.Runtime, daemonMark, "run")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Release()

	// A second daemon that goes on would run until it is stopped.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out, errs lockedBuf
	code := runDaemon(ctx, []string{"--config", e.cfg}, &out, &errs)
	const want = "cloudferry run: CloudFerry is already running; this second daemon ends\n"
	if code != 1 || errs.String() != want {
		t.Errorf("exit %d, stderr:\n%s\nwant 1 and %q", code, errs.String(), want)
	}
	if _, err := os.Stat(lockPath(env.Dirs.Runtime, "t")); !os.IsNotExist(err) {
		t.Errorf("the pair's lock was taken (%v)", err)
	}
}
