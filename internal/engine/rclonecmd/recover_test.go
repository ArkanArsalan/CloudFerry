package rclonecmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

func writeLock(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestClearStaleLock(t *testing.T) {
	if _, ok := pidCmdline(os.Getpid()); !ok {
		t.Skip("no process command lines on this platform")
	}
	dir := t.TempDir()
	r := &Runner{}
	lockJSON := func(pid int) string {
		return fmt.Sprintf(`{"Session":"x","PID":"%d","TimeRenewed":"","TimeExpires":""}`, pid)
	}

	// A PID that is certainly dead: a child we started and reaped.
	c := exec.Command("true")
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	dead := writeLock(t, dir, "dead.lck", lockJSON(c.ProcessState.Pid()))
	// Alive, but this test binary is not "rclone bisync <workdir>".
	notRclone := writeLock(t, dir, "notrclone.lck", lockJSON(os.Getpid()))
	// Alive and looks like rclone bisync on this workdir: $0=rclone, $1=bisync, $2=workdir.
	sh := exec.Command("sh", "-c", "sleep 30; :", "rclone", "bisync", dir)
	if err := sh.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sh.Process.Kill(); sh.Wait() }) // only the PID we started
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cl, ok := pidCmdline(sh.Process.Pid); ok && strings.Contains(cl, "bisync") {
			break
		}
	}
	live := writeLock(t, dir, "live.lck", lockJSON(sh.Process.Pid))
	// The numeric form is accepted too.
	deadNum := writeLock(t, dir, "deadnum.lck", fmt.Sprintf(`{"PID":%d}`, c.ProcessState.Pid()))
	bad := writeLock(t, dir, "bad.lck", "not json")
	other := writeLock(t, dir, "keep.lst", "listing") // never touched

	removed, err := r.ClearStaleLock(dir)
	if err != nil || !removed {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	for p, wantKept := range map[string]bool{dead: false, deadNum: false, notRclone: false, live: true, bad: true, other: true} {
		if _, err := os.Stat(p); (err == nil) != wantKept {
			t.Errorf("%s: kept=%v, want %v", filepath.Base(p), err == nil, wantKept)
		}
	}
}

func listDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	m := map[string]string{}
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			b, _ := os.ReadFile(p)
			m[rel] = string(b)
		}
		return nil
	})
	return m
}

func keys(m map[string]string) []string {
	var k []string
	for n := range m {
		k = append(k, n)
	}
	sort.Strings(k)
	return k
}

// A run that fails on an unreadable file leaves the listings as *.lst-err;
// RepairListings restores them and the next run is OK, nothing lost.
func TestRealRepairListings(t *testing.T) {
	e := newReal(t)
	e.write(e.local, "a.txt", "a")
	e.write(e.remote, "r.txt", "r")
	e.link()
	e.write(e.local, "good.txt", "g")
	e.write(e.remote, "fromcloud.txt", "c")
	e.write(e.local, "bad.txt", "b")
	bad := filepath.Join(e.local, "bad.txt")
	if err := os.Chmod(bad, 0); err != nil {
		t.Fatal(err)
	}
	e.want(e.sync(false), engine.NeedsRepair)
	if m, _ := filepath.Glob(filepath.Join(e.work, "*.lst-err")); len(m) != 2 {
		t.Fatalf("expected two .lst-err files, got %v", m)
	}
	if err := os.Chmod(bad, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := e.runner.RepairListings(e.work); err != nil {
		t.Fatal(err)
	}
	if m, _ := filepath.Glob(filepath.Join(e.work, "*.lst-*")); len(m) != 0 {
		t.Fatalf("leftover listing files: %v", m)
	}
	e.want(e.sync(false), engine.OK)
	l, r := listDir(t, e.local), listDir(t, e.remote)
	for name, content := range map[string]string{"a.txt": "a", "r.txt": "r", "good.txt": "g", "fromcloud.txt": "c", "bad.txt": "b"} {
		if l[name] != content || r[name] != content {
			t.Errorf("%s: local %q remote %q, want %q on both", name, l[name], r[name], content)
		}
	}
	if !reflect.DeepEqual(keys(l), keys(r)) {
		t.Errorf("file sets differ: local %v remote %v", keys(l), keys(r))
	}
}
