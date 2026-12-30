package rclonecmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

// QA: a run that already deleted, conflict-renamed and copied before failing
// on an unreadable file. After RepairListings the next sync must not delete
// anything that was not deleted by the user, and no version of a conflicting
// file may be lost.
func TestRealRepairAfterPartlyDoneRun(t *testing.T) {
	e := newReal(t)
	for _, n := range []string{"del_local", "del_remote", "keep1", "keep2", "keep3", "keep4", "keep5", "keep6"} {
		e.write(e.local, n+".txt", n)
	}
	e.write(e.local, "conf.txt", "base")
	e.link()
	old := time.Now().Add(-30 * time.Minute)
	os.Remove(filepath.Join(e.local, "del_local.txt"))   // user deleted locally
	os.Remove(filepath.Join(e.remote, "del_remote.txt")) // deleted in the cloud
	e.write(e.local, "conf.txt", "LOCALVER")
	e.write(e.remote, "conf.txt", "CLOUDVER")
	os.Chtimes(filepath.Join(e.remote, "conf.txt"), old, old)
	e.write(e.local, "bad.txt", "b")
	e.write(e.local, "new.txt", "n")
	bad := filepath.Join(e.local, "bad.txt")
	restore := testutil.Unreadable(t, bad)
	res := e.sync(true) // force: the delete guard is not what is tested here
	e.want(res, engine.NeedsRepair)
	restore()
	if err := e.runner.RepairListings(e.work); err != nil {
		t.Fatal(err)
	}
	e.want(e.sync(true), engine.OK)

	// Every content that ever existed must still be on at least one side
	// (or in the trash), except the two files the user deleted.
	all := map[string]bool{}
	for _, side := range []string{e.local, e.remote, e.trash} {
		filepath.WalkDir(side, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				b, _ := os.ReadFile(p)
				all[string(b)] = true
			}
			return nil
		})
	}
	for _, c := range []string{"LOCALVER", "CLOUDVER", "b", "n", "keep1", "keep2", "keep3", "keep4", "keep5", "keep6"} {
		if !all[c] {
			t.Errorf("content %q lost on every side", c)
		}
	}
	for _, name := range []string{"del_local.txt", "del_remote.txt"} {
		if e.exists(e.local, name) != e.exists(e.remote, name) {
			t.Errorf("%s differs between sides after recovery", name)
		}
	}
	l, r := listDir(t, e.local), listDir(t, e.remote)
	if len(l) != len(r) {
		t.Errorf("sides differ: local %v remote %v", keys(l), keys(r))
	}
	for k := range l {
		if strings.HasSuffix(k, ".lst-err") {
			t.Errorf("stray %s", k)
		}
	}
}

// Only one side's .lst-err exists, and a .lst sits next to a .lst-err: the
// repair must restore the older listing and never fail or delete user files.
func TestRealRepairPartialListings(t *testing.T) {
	dir := t.TempDir()
	w := func(n, c string) { os.WriteFile(filepath.Join(dir, n), []byte(c), 0o600) }
	w("p1.path1.lst-err", "old1")
	w("p1.path1.lst", "newer-stale")
	w("p1.path1.lst-new", "partial")
	w("p1.path2.lst", "keep2") // no -err for side 2: untouched
	w("p1.path2.lst-new", "orphan-new")
	if err := (&Runner{}).RepairListings(dir); err != nil {
		t.Fatal(err)
	}
	got := listDir(t, dir)
	if got["p1.path1.lst"] != "old1" || got["p1.path2.lst"] != "keep2" {
		t.Errorf("listings after repair: %v", got)
	}
	if _, ok := got["p1.path1.lst-new"]; ok {
		t.Error("lst-new of repaired side kept")
	}
	if _, ok := got["p1.path1.lst-err"]; ok {
		t.Error("lst-err kept")
	}
}
