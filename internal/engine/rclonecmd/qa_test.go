package rclonecmd

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// Hostile Local/Dest values reach rclone as single argv elements, never as flags.
func TestQAHostilePathsStayOneArgv(t *testing.T) {
	e := newFake(t, scenario{})
	base := filepath.Dir(e.req.Local)
	gap := "\n"
	if runtime.GOOS == "windows" {
		gap = " " // no file name can hold a line break there
	}
	local := filepath.Join(base, "-r --resync"+gap+"--force x")
	if err := os.Mkdir(local, 0o700); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(base, "dest dir"+gap+"--resync")
	e.req.Local, e.req.Dest = local, dest
	e.sync(context.Background())
	args, _ := e.dumped()
	if args[0] != "bisync" || args[1] != local || args[2] != dest {
		t.Fatalf("paths not passed as single elements: %q", args[:3])
	}
	for _, a := range args {
		if a == "--resync" || a == "--force" {
			t.Fatalf("injected flag %q in %q", a, args)
		}
	}
}

// A failed run must never be OK, and user-needed states must win over
// retry/offline/auth wording that may appear in the same log.
func TestQAClassifyPriorities(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
		want  engine.Outcome
	}{
		{"guard beats listing error", []string{lvl("error", "There were errors while building listings."), lvl("error", "too many deletes (>25%, 6 of 21)")}, engine.DeleteGuard},
		{"guard beats offline", []string{lvl("error", "dial tcp: no such host"), lvl("error", "too many deletes (>25%)")}, engine.DeleteGuard},
		{"access beats offline", []string{lvl("error", "connection refused"), lvl("error", "Access test failed: Path1 count 1, Path2 count 0")}, engine.AccessCheckFailed},
		{"relink beats auth", []string{lvl("error", "unauthorized"), lvl("error", "filters file has changed (must run --resync)")}, engine.NeedsRelink},
		{"not linked beats offline", []string{lvl("error", "dial tcp: i/o timeout"), lvl("error", "cannot find prior Path1 or Path2 listings")}, engine.NotLinked},
		{"offline before repair", []string{lvl("error", "Failed to copy: dial tcp: no such host"), lvl("error", "Must run --resync to recover.")}, engine.Offline},
		{"unknown error is fatal, not retryable", []string{lvl("error", "something new")}, engine.Fatal},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := newLogState(nil)
			for _, l := range c.lines {
				st.add(l)
			}
			for _, exit := range []int{1, 2, 7} {
				if got, msg := classify(exit, false, st); got != c.want || got == engine.OK {
					t.Fatalf("exit %d: got %v (%s), want %v", exit, got, msg, c.want)
				}
			}
		})
	}
}

// DEFECT (minor): the Auth/Offline texts are matched anywhere in an error
// line, including a file name. A copy error on "2fa-codes.txt" must stay a
// repair case, not "sign in again".
func TestQAFileNameDoesNotSetAuth(t *testing.T) {
	st := newLogState(nil)
	st.add(lvl("error", "Failed to copy: permission denied: /home/u/2fa-codes.txt"))
	st.add(lvl("error", "Bisync critical error: permission denied"))
	st.add(lvl("error", "Must run --resync to recover."))
	if got, _ := classify(7, false, st); got != engine.NeedsRepair {
		t.Fatalf("got %v, want NeedsRepair", got)
	}
}

// Heavy stderr must not deadlock the runner.
func TestQANoisyStderrNoDeadlock(t *testing.T) {
	lines := make([]string, 60000)
	for i := range lines {
		lines[i] = `{"level":"info","msg":"Copied (new)","object":"` + strings.Repeat("a", 80) + `"}`
	}
	e := newFake(t, scenario{Lines: lines, BigLine: 3 << 20})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res := e.sync(ctx)
	if res.Outcome != engine.OK || res.Copied != 60000 {
		t.Fatalf("outcome %v copied %d", res.Outcome, res.Copied)
	}
}

// rclone cannot be started: an error, and no trash dir left behind.
func TestQABinaryMissingCleansTrash(t *testing.T) {
	e := newFake(t, scenario{})
	e.runner.RclonePath = filepath.Join(filepath.Dir(e.req.Local), "no-such-rclone")
	if _, err := e.runner.Sync(context.Background(), e.req); err == nil {
		t.Fatal("expected error")
	}
	ents, _ := os.ReadDir(e.trashRt)
	if len(ents) != 0 {
		t.Fatalf("trash dirs left: %v", ents)
	}
}

// WriteFilters must be safe on its own: no way to add a rule line.
func TestQAFiltersInjection(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"x\n+ *", "x\r+ *", "x\n- y"} {
		f := filepath.Join(dir, "f")
		if err := WriteFilters(f, []string{p}); err == nil {
			t.Errorf("pattern %q accepted", p)
		}
		if _, err := os.Stat(f); err == nil {
			t.Errorf("file written for %q", p)
		}
	}
}

// DEFECT (minor, defence in depth): rclone regex syntax in a pattern
// ("{{.*}}") would hide the whole tree from bisync. Config validation forbids
// braces, but this package should refuse them too.
func TestQAFiltersRefuseRegexBraces(t *testing.T) {
	f := filepath.Join(t.TempDir(), "f")
	if err := WriteFilters(f, []string{"{{.*}}"}); err == nil {
		t.Fatal("regex pattern accepted")
	}
}

// FR-9a: a local file overwritten by a remote change leaves the old version in the trash dir.
func TestQARealOverwriteKeepsOldVersion(t *testing.T) {
	e := newReal(t)
	for _, n := range []string{"a", "b", "c", "d"} {
		e.write(e.local, n+".txt", n)
	}
	e.write(e.local, "doc.txt", "old local")
	e.link()
	e.write(e.remote, "doc.txt", "new from cloud")
	future := time.Now().Add(time.Minute)
	os.Chtimes(filepath.Join(e.remote, "doc.txt"), future, future)
	res := e.sync(false)
	e.want(res, engine.OK)
	if e.read(e.local, "doc.txt") != "new from cloud" {
		t.Fatalf("local not updated: %q", e.read(e.local, "doc.txt"))
	}
	if got := e.read(res.TrashDir, "doc.txt"); got != "old local" {
		t.Fatalf("old version not in trash dir %s: %q", res.TrashDir, got)
	}
}

// Edited locally, deleted remotely: the edit must survive on both sides.
func TestQARealEditedLocalDeletedRemoteKeepsEdit(t *testing.T) {
	e := newReal(t)
	for _, n := range []string{"a", "b", "c", "d"} {
		e.write(e.local, n+".txt", n)
	}
	e.write(e.local, "doc.txt", "base")
	e.link()
	e.write(e.local, "doc.txt", "precious edit")
	os.Remove(filepath.Join(e.remote, "doc.txt"))
	res := e.sync(false)
	e.want(res, engine.OK)
	if e.read(e.local, "doc.txt") != "precious edit" || e.read(e.remote, "doc.txt") != "precious edit" {
		t.Fatalf("edit lost: local %q remote %q", e.read(e.local, "doc.txt"), e.read(e.remote, "doc.txt"))
	}
}

// DEFECT (minor-major): sigKey patterns are matched against the whole line,
// file names included, at any level, and sigKey wins over every other signal.
// A file named like rclone's key error would turn an unrelated failure
// (here a delete-guard stop) into KeyUnavailable, hiding the guard from the user.
func TestQAFileNameDoesNotSetKeyUnavailable(t *testing.T) {
	st := newLogState(nil)
	st.add(lvl("error", "Failed to copy: permission denied: /home/u/unable to decrypt configuration.txt"))
	st.add(lvl("error", "Safety abort: too many deletes"))
	if got, _ := classify(7, false, st); got == engine.KeyUnavailable {
		t.Fatalf("a file name made the run KeyUnavailable; want DeleteGuard")
	} else if got != engine.DeleteGuard {
		t.Fatalf("got %v, want DeleteGuard", got)
	}
}
