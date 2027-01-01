package rclonecmd

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

func writeLock(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// deadPID returns the PID of a process of this test that has ended.
func deadPID(t *testing.T) int {
	t.Helper()
	c := exec.Command(fakeProgram(t, t.TempDir(), "other", scenario{}))
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	return c.ProcessState.Pid()
}

// running starts a fake of this name that stays until the test ends.
func running(t *testing.T, name string, args ...string) *exec.Cmd {
	t.Helper()
	c := exec.Command(fakeProgram(t, t.TempDir(), name, scenario{SleepMs: 30000}), args...)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() }) // only the PID we started
	// Right after Start, Linux may not show the command line of the new program yet.
	want := []byte(strings.Join(args, "\x00") + "\x00")
	for end := time.Now().Add(10 * time.Second); runtime.GOOS == "linux"; time.Sleep(time.Millisecond) {
		if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", c.Process.Pid)); err == nil && len(b) > 0 && bytes.HasSuffix(b, want) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("no command line of %s", name)
		}
	}
	return c
}

// needsProcessCheck skips where the product cannot look at other processes.
func needsProcessCheck(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("no process command lines on this platform")
	}
}

func TestClearStaleLock(t *testing.T) {
	needsProcessCheck(t)
	dir := t.TempDir()
	r := &Runner{}
	lockJSON := func(pid int) string {
		return fmt.Sprintf(`{"Session":"x","PID":"%d","TimeRenewed":"","TimeExpires":""}`, pid)
	}

	gone := deadPID(t)
	dead := writeLock(t, dir, "dead.lck", lockJSON(gone))
	// Alive, but another program.
	notRclone := writeLock(t, dir, "notrclone.lck", lockJSON(running(t, "other").Process.Pid))
	// Alive and looks like rclone bisync on this workdir.
	live := writeLock(t, dir, "live.lck", lockJSON(running(t, "rclone", "bisync", dir).Process.Pid))
	// The numeric form is accepted too.
	deadNum := writeLock(t, dir, "deadnum.lck", fmt.Sprintf(`{"PID":%d}`, gone))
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

// failsAndRepairs checks the result of a run that failed on an unreadable file.
// Elsewhere the listings are then set aside and the pair needs repair; on
// Windows the file is held open, and the runner repairs them at once (held.go).
func failsAndRepairs(e *realEnv, res engine.Result) {
	e.t.Helper()
	m, _ := filepath.Glob(filepath.Join(e.work, "*.lst-err"))
	if runtime.GOOS == "windows" {
		e.want(res, engine.Retryable)
		if len(m) != 0 {
			e.t.Fatalf("listings not repaired: %v", m)
		}
		return
	}
	e.want(res, engine.NeedsRepair)
	if len(m) != 2 {
		e.t.Fatalf("expected two .lst-err files, got %v", m)
	}
}

// repair does what is left to do before the next run: nothing on Windows.
func repair(e *realEnv) {
	e.t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	if err := e.runner.RepairListings(e.work); err != nil {
		e.t.Fatal(err)
	}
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
	restore := testutil.Unreadable(t, bad)
	failsAndRepairs(e, e.sync(false))
	restore()
	repair(e)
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
