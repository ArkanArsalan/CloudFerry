package rclonecmd

import (
	"context"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// M-0.1 QA. Real rclone 1.75.2 writes the lock file as
//
//	{"Session":"<workdir>/<pair>","PID":"341706","TimeRenewed":"...","TimeExpires":"2226-..."}
//
// that is, PID is a JSON STRING (captured from a live `rclone bisync`).
// ClearStaleLock decodes it into an int, so every real lock is "unparsable"
// and is never cleared (defect M01-1).
func TestM01StaleLockWithRealRcloneFormat(t *testing.T) {
	if _, ok := pidCmdline(os.Getpid()); !ok {
		t.Skip("no process command lines on this platform")
	}
	c := exec.Command("true")
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	lock := writeLock(t, dir, "pair.lck",
		`{"Session":"`+dir+`/pair","PID":"`+itoa(c.ProcessState.Pid())+`","TimeRenewed":"2026-11-13T23:55:09.859205257+07:00","TimeExpires":"2226-09-26T23:55:09.8592053+07:00"}`)
	removed, err := (&Runner{}).ClearStaleLock(dir)
	if err != nil || !removed {
		t.Fatalf("a lock of a dead PID in rclone's real format was not cleared: removed=%v err=%v", removed, err)
	}
	if _, err := os.Stat(lock); err == nil {
		t.Fatal("stale lock still there")
	}
}

// A real rclone killed with SIGKILL (what systemd does after TimeoutStopSec,
// or a crash) leaves its lock behind; the next Sync must recover by itself.
func TestM01RealKilledRcloneDoesNotBlockNextSync(t *testing.T) {
	e := newReal(t)
	e.write(e.local, "a.txt", "a")
	e.link()
	big := make([]byte, 3<<20)
	rand.Read(big)
	if err := os.WriteFile(filepath.Join(e.local, "big.bin"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	trash, err := makeTrashDir(e.trash, e.local)
	if err != nil {
		t.Fatal(err)
	}
	args := append(Args(e.req(false), trash, e.cfg), "--bwlimit", "100k")
	cmd := exec.Command(e.rclone, args...)
	cmd.Env = buildEnv(os.Environ())
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var found bool
	for i := 0; i < 100 && !found; i++ {
		l, _ := filepath.Glob(filepath.Join(e.work, "*.lck"))
		found = len(l) > 0
		time.Sleep(100 * time.Millisecond)
	}
	if !found {
		cmd.Process.Kill()
		cmd.Wait()
		t.Skip("rclone never showed a lock file")
	}
	time.Sleep(500 * time.Millisecond)
	cmd.Process.Kill() // exactly the PID we started
	cmd.Wait()

	res, err := e.runner.Sync(context.Background(), e.req(false))
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != engine.OK {
		t.Fatalf("after a killed rclone the next sync is %v (%s); the stale lock was not cleared", res.Outcome, res.Message)
	}
	if e.read(e.remote, "a.txt") != "a" || len(e.read(e.remote, "big.bin")) != len(big) {
		t.Errorf("files not in sync after recovery")
	}
}

// The local folder is replaced by a symlink to an empty folder (or any folder
// without the marker) while the daemon runs. The runner uses the path it was
// given, so rclone follows the symlink: the access check must stop it and the
// cloud copy must stay intact (I2).
func TestM01LocalReplacedBySymlinkDeletesNothing(t *testing.T) {
	e := newReal(t)
	for _, n := range []string{"a", "b", "c", "d"} {
		e.write(e.local, n+".txt", n)
	}
	e.link()
	elsewhere := filepath.Join(filepath.Dir(e.local), "elsewhere")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(e.local, e.local+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, e.local); err != nil {
		t.Fatal(err)
	}
	res := e.sync(true) // even with force
	if res.Outcome == engine.OK {
		t.Fatalf("sync of an empty symlink target succeeded")
	}
	for _, n := range []string{"a", "b", "c", "d"} {
		if e.read(e.remote, n+".txt") != n {
			t.Errorf("%s.txt was lost in the cloud (outcome %v)", n, res.Outcome)
		}
	}
}

// remote paths and local paths with spaces and non-ASCII characters reach
// rclone as one argument each.
func TestM01SpacesAndUnicodeInPaths(t *testing.T) {
	e := newReal(t)
	base := filepath.Dir(e.local)
	e.local = filepath.Join(base, "mein Ordner ünï 日本")
	e.remote = filepath.Join(base, "Cloud Ferry/zweiter ordner é")
	e.work = filepath.Join(base, "w x")
	e.trash = filepath.Join(base, "t x")
	for _, d := range []string{e.local, e.remote} {
		os.MkdirAll(d, 0o755)
	}
	e.write(e.local, "a b.txt", "x")
	e.link()
	e.write(e.local, "d é/neu datei.txt", "y")
	res := e.sync(false)
	e.want(res, engine.OK)
	if e.read(e.remote, "d é/neu datei.txt") != "y" || e.read(e.remote, "a b.txt") != "x" {
		t.Fatalf("files did not arrive: %v", keys(listDir(t, e.remote)))
	}
}
