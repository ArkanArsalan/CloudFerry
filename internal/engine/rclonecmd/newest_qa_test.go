package rclonecmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// QA (T-1.0.12): real rclone on local temp dirs only (see newReal).

// Many files conflict at once (both directions, odd names). Whatever the next
// sync does about the renamed cloud copies (the delete guard may trip), every
// loser is in the trash with its own content and every winner is in place on
// both sides; a confirmed next sync converges.
func TestQANewestManyConflictsThenNextSync(t *testing.T) {
	e := newReal(t)
	const n = 8
	name := func(i int) string { return fmt.Sprintf("d é/my doc %d ü.txt", i) }
	for i := 0; i < n; i++ {
		e.write(e.local, name(i), "base")
	}
	e.link()
	for i := 0; i < n; i++ {
		e.write(e.local, name(i), fmt.Sprintf("local %d", i))
		e.write(e.remote, name(i), fmt.Sprintf("cloud %d!", i))
		lt, ct := tOld, tNew // cloud wins on even, local wins on odd
		if i%2 == 1 {
			lt, ct = tNew, tOld
		}
		e.touch(e.local, name(i), lt)
		e.touch(e.remote, name(i), ct)
	}
	res := e.sync(false)
	e.want(res, engine.OK)
	check := func(stage string) {
		for i := 0; i < n; i++ {
			win, lose := fmt.Sprintf("cloud %d!", i), fmt.Sprintf("local %d", i)
			if i%2 == 1 {
				win, lose = lose, win
			}
			if e.read(e.local, name(i)) != win || e.read(e.remote, name(i)) != win {
				t.Fatalf("%s: winner %d: %q / %q, want %q", stage, i, e.read(e.local, name(i)), e.read(e.remote, name(i)), win)
			}
			found := false
			for _, it := range e.trashed() {
				if it.Path == name(i) && e.read(filepath.Join(e.trash, it.RunID), it.Path) == lose {
					found = true
				}
			}
			if !found {
				t.Fatalf("%s: loser %d (%q) is not in the trash: %+v", stage, i, lose, e.trashed())
			}
		}
	}
	check("after run 1")
	res2 := e.sync(false)
	// The cloud copies were removed in run 1: no delete, no guard prompt.
	e.want(res2, engine.OK)
	if res2.Deleted != 0 {
		t.Fatalf("second sync deleted %d files", res2.Deleted)
	}
	check("after the next sync")
	for _, side := range []string{e.local, e.remote} {
		for _, f := range files(t, side) {
			if filepath.Ext(f) == ".txt" && len(f) > 12 && (f[len(f)-13:len(f)-4] == ".conflict1" || f[len(f)-13:len(f)-4] == ".conflict2") {
				t.Fatalf("leftover conflict copy %s in %s", f, side)
			}
		}
	}
}

// A user's own file called doc.conflict1.txt is never touched: the real
// conflict gets another copy name and the loser is still saved.
func TestQANewestUserFileNamedLikeConflictCopy(t *testing.T) {
	e := newReal(t)
	e.write(e.local, "dir/doc.conflict1.txt", "user's own file")
	e.conflict(tNew, tOld)
	if e.read(e.local, "dir/doc.conflict1.txt") != "user's own file" || e.read(e.remote, "dir/doc.conflict1.txt") != "user's own file" {
		t.Fatalf("the user's file changed: %v / %v", files(t, e.local), files(t, e.remote))
	}
	items := e.trashed()
	if len(items) != 1 || items[0].Path != "dir/doc.txt" || e.read(filepath.Join(e.trash, items[0].RunID), "dir/doc.txt") != "cloud edit!" {
		t.Fatalf("loser not saved: %+v", items)
	}
	e.want(e.sync(false), engine.OK)
	if e.read(e.remote, "dir/doc.conflict1.txt") != "user's own file" || e.read(e.local, "dir/doc.txt") != "local edit" {
		t.Fatalf("after the next sync: %v / %v", files(t, e.local), files(t, e.remote))
	}
}

// trashLosers does nothing for a run that did not end OK, and a name that is
// already in the trash leaves the conflict copy where it is (still reported).
func TestQATrashLosersOnlyOKAndNeverOverwrites(t *testing.T) {
	e := newReal(t)
	e.keepBoth = true // stands for "trashLosers has not run yet"
	run := e.conflict(tNew, tOld)
	cp := "dir/doc.conflict1.txt"
	dir := filepath.Join(e.trash, "20260101T000000Z-1")
	os.MkdirAll(dir, 0o700)
	mk := func(o engine.Outcome) engine.Result {
		return engine.Result{Outcome: o, TrashDir: dir, Transfers: append([]engine.Transfer(nil), run.Transfers...), Conflicts: []string{"dir/doc.txt"}}
	}
	nr := e.req(false)
	nr.KeepBoth = false
	for _, o := range []engine.Outcome{engine.Retryable, engine.DeleteGuard, engine.PartlyBlocked} {
		r := mk(o)
		e.runner.trashLosers(nr, &r)
		if !e.exists(e.local, cp) || len(r.Conflicts) != 1 {
			t.Fatalf("outcome %v: trashLosers acted", o)
		}
	}
	e.write(dir, "dir/doc.txt", "already here")
	r := mk(engine.OK)
	e.runner.trashLosers(nr, &r)
	if e.read(e.local, cp) != "cloud edit!" || e.read(dir, "dir/doc.txt") != "already here" || len(r.Conflicts) != 1 {
		t.Fatal("an existing trash entry was overwritten or the copy was dropped")
	}
}

// First sync, local newer, the upload fails after the old cloud version was
// saved: the cloud file and the local file are untouched and the old cloud
// version is in the trash.
func TestQAFirstLinkUploadFailsKeepsEverything(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not stop root")
	}
	e, req := firstLink(t, tNew, tOld)
	p, err := e.runner.PreviewLink(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(e.remote, 0o500); err != nil { // cloud folder not writable: the upload fails
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(e.remote, 0o700) })
	if _, err := e.runner.ApplyLink(context.Background(), req, p); err == nil {
		t.Fatal("expected the apply to fail")
	}
	os.Chmod(e.remote, 0o700)
	if e.read(e.local, "doc.txt") != "local version" || e.read(e.remote, "doc.txt") != "cloud version!" {
		t.Fatalf("a side was changed: %q / %q", e.read(e.local, "doc.txt"), e.read(e.remote, "doc.txt"))
	}
	items := e.trashed()
	if len(items) != 1 || e.read(filepath.Join(e.trash, items[0].RunID), "doc.txt") != "cloud version!" {
		t.Fatalf("old cloud version not saved: %+v", items)
	}
}
