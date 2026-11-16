package rclonecmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
)

// Real rclone on two local temp dirs (see newReal): no remote is ever named.

var (
	tOld = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	tNew = time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
)

func (e *realEnv) touch(side, rel string, t time.Time) {
	e.t.Helper()
	if err := os.Chtimes(filepath.Join(side, rel), t, t); err != nil {
		e.t.Fatal(err)
	}
}

// conflict links doc.txt, edits it on both sides with the given times, and runs one sync.
func (e *realEnv) conflict(localTime, cloudTime time.Time) engine.Result {
	e.t.Helper()
	e.write(e.local, "dir/doc.txt", "base")
	e.link()
	e.write(e.local, "dir/doc.txt", "local edit")
	e.write(e.remote, "dir/doc.txt", "cloud edit!")
	e.touch(e.local, "dir/doc.txt", localTime)
	e.touch(e.remote, "dir/doc.txt", cloudTime)
	res := e.sync(false)
	e.want(res, engine.OK)
	return res
}

func (e *realEnv) trashed() []trash.Item {
	e.t.Helper()
	items, err := trash.Trash{Root: e.trash}.List()
	if err != nil {
		e.t.Fatal(err)
	}
	return items
}

// Normal sync, the cloud copy is newer: the local (older) file ends in the trash
// under its original path; the loser's renamed copies are gone from this computer
// and the next sync removes the cloud copy; restoring gives the old content back.
func TestNewestCloudWinsLocalLoserToTrash(t *testing.T) {
	e := newReal(t)
	res := e.conflict(tOld, tNew)
	if e.read(e.local, "dir/doc.txt") != "cloud edit!" || e.read(e.remote, "dir/doc.txt") != "cloud edit!" {
		t.Fatalf("winner not in place: %q / %q", e.read(e.local, "dir/doc.txt"), e.read(e.remote, "dir/doc.txt"))
	}
	if e.exists(e.local, "dir/doc.conflict1.txt") || len(res.Conflicts) != 0 {
		t.Fatalf("a conflict copy is left locally: %v", files(t, e.local))
	}
	want := engine.Transfer{Op: engine.OpReplaced, Path: "dir/doc.txt", Winner: engine.SideCloud}
	if !hasTransfer(res, want) {
		t.Fatalf("transfers %+v lack %+v", res.Transfers, want)
	}
	items := e.trashed()
	if len(items) != 1 || items[0].Path != "dir/doc.txt" || e.read(res.TrashDir, "dir/doc.txt") != "local edit" {
		t.Fatalf("trash = %+v", items)
	}
	// The cloud copy was removed in the same run, so the next sync has nothing to do.
	res2 := e.sync(false)
	e.want(res2, engine.OK)
	if res2.Deleted != 0 || res2.Copied != 0 {
		t.Fatalf("next sync not clean: deleted %d copied %d", res2.Deleted, res2.Copied)
	}
	if e.exists(e.remote, "dir/doc.conflict1.txt") || e.read(e.remote, "dir/doc.txt") != "cloud edit!" || e.read(e.local, "dir/doc.txt") != "cloud edit!" {
		t.Fatalf("after the second sync: local %v cloud %v", files(t, e.local), files(t, e.remote))
	}
	// Restore puts the old content back (never over the winner).
	as, err := trash.Trash{Root: e.trash}.Restore(items[0], e.local)
	if err != nil || e.read(filepath.Dir(as), filepath.Base(as)) != "local edit" || e.read(e.local, "dir/doc.txt") != "cloud edit!" {
		t.Fatalf("restore: %q %v", as, err)
	}
}

// Normal sync, the local file is newer: the OLD CLOUD content is saved into the
// local trash (it exists only there once the cloud copy is removed) and restores.
func TestNewestLocalWinsCloudLoserToTrash(t *testing.T) {
	e := newReal(t)
	res := e.conflict(tNew, tOld)
	if e.read(e.local, "dir/doc.txt") != "local edit" || e.read(e.remote, "dir/doc.txt") != "local edit" {
		t.Fatalf("winner not in place: %q / %q", e.read(e.local, "dir/doc.txt"), e.read(e.remote, "dir/doc.txt"))
	}
	if !hasTransfer(res, engine.Transfer{Op: engine.OpReplaced, Path: "dir/doc.txt", Winner: engine.SideLocal}) {
		t.Fatalf("transfers %+v", res.Transfers)
	}
	items := e.trashed()
	if len(items) != 1 || e.read(res.TrashDir, "dir/doc.txt") != "cloud edit!" {
		t.Fatalf("the cloud loser is not in the trash: %+v", items)
	}
	e.want(e.sync(false), engine.OK)
	if e.exists(e.remote, "dir/doc.conflict2.txt") || len(files(t, e.remote)) != 2 { // doc.txt + marker
		t.Fatalf("cloud after the second sync: %v", files(t, e.remote))
	}
	as, err := trash.Trash{Root: e.trash}.Restore(items[0], e.local)
	if err != nil || e.read(filepath.Dir(as), filepath.Base(as)) != "cloud edit!" {
		t.Fatalf("restore: %q %v", as, err)
	}
}

// Equal times: keep both, as before (conflictN naming, nothing in the trash).
func TestNewestTieKeepsBoth(t *testing.T) {
	e := newReal(t)
	res := e.conflict(tOld, tOld)
	for _, n := range []string{"dir/doc.conflict1.txt", "dir/doc.conflict2.txt"} {
		if !e.exists(e.local, n) || !e.exists(e.remote, n) {
			t.Fatalf("%s missing; local %v", n, files(t, e.local))
		}
	}
	if len(e.trashed()) != 0 || len(res.Conflicts) == 0 {
		t.Fatalf("trash %+v conflicts %v", e.trashed(), res.Conflicts)
	}
	for _, tr := range res.Transfers {
		if tr.Op == engine.OpReplaced {
			t.Fatalf("a tie was replaced: %+v", tr)
		}
	}
}

// conflicts = "keep-both": exactly the old behaviour; the loser stays beside the winner.
func TestKeepBothUnchanged(t *testing.T) {
	e := newReal(t)
	e.keepBoth = true
	res := e.conflict(tOld, tNew)
	if e.read(e.local, "dir/doc.txt") != "cloud edit!" || e.read(e.local, "dir/doc.conflict1.txt") != "local edit" ||
		!e.exists(e.remote, "dir/doc.conflict1.txt") {
		t.Fatalf("keep-both result: %v", files(t, e.local))
	}
	if len(e.trashed()) != 0 || len(res.Conflicts) == 0 || !hasTransfer(res, engine.Transfer{Op: engine.OpConflict, Path: "dir/doc.txt", Copy: "dir/doc.conflict1.txt", Winner: engine.SideCloud}) {
		t.Fatalf("trash %+v transfers %+v", e.trashed(), res.Transfers)
	}
}

// A crash after rclone renamed the loser but before it was moved to the trash
// leaves every version on disk on both sides (the loser as a conflict copy).
func TestNewestCrashBeforeTrashKeepsAllVersions(t *testing.T) {
	e := newReal(t)
	e.keepBoth = true // stands for "bisync finished, trashLosers never ran"
	run := e.conflict(tNew, tOld)
	cp := "dir/doc.conflict1.txt" // num naming: the first conflict copy, whichever side lost
	for side, want := range map[string]map[string]string{
		e.local:  {"dir/doc.txt": "local edit", cp: "cloud edit!"},
		e.remote: {"dir/doc.txt": "local edit", cp: "cloud edit!"},
	} {
		for n, c := range want {
			if e.read(side, n) != c {
				t.Fatalf("%s in %s = %q, want %q", n, side, e.read(side, n), c)
			}
		}
	}
	// The same state finished by trashLosers (as the next-run recovery would): saved, not lost.
	res := engine.Result{Outcome: engine.OK, TrashDir: filepath.Join(e.trash, "20260101T000000Z-1"),
		Transfers: run.Transfers}
	if err := os.MkdirAll(res.TrashDir, 0o700); err != nil {
		t.Fatal(err)
	}
	nr := e.req(false)
	nr.KeepBoth = false
	e.runner.trashLosers(nr, &res)
	if e.read(res.TrashDir, "dir/doc.txt") != "cloud edit!" || e.exists(e.remote, cp) || e.exists(e.local, cp) {
		t.Fatal("the loser must be in the trash; the cloud copy is removed only after that")
	}
}

func hasTransfer(res engine.Result, want engine.Transfer) bool {
	for _, t := range res.Transfers {
		if t == want {
			return true
		}
	}
	return false
}

// firstLink sets up a first link with doc.txt on both sides at the given times.
func firstLink(t *testing.T, localTime, cloudTime time.Time) (*realEnv, engine.LinkRequest) {
	e, req := newLinkEnv(t)
	if _, err := e.runner.PreviewLink(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	e.seedRemote()
	e.touch(e.local, "doc.txt", localTime)
	e.touch(e.remote, "doc.txt", cloudTime)
	return e, req
}

// First sync, cloud newer: the preview lists it as replaced, the local older
// copy ends in the trash, the cloud version comes down, nothing is renamed.
func TestFirstLinkCloudNewerReplacesLocal(t *testing.T) {
	e, req := firstLink(t, tOld, tNew)
	p, err := e.runner.PreviewLink(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.Replaced, []engine.Replace{{Path: "doc.txt", Newer: engine.SideCloud}}) || len(p.Differ) != 0 || len(p.LocalRenames) != 0 {
		t.Fatalf("preview: %+v", p)
	}
	res, err := e.runner.ApplyLink(context.Background(), req, p)
	if err != nil || res.Outcome != engine.OK {
		t.Fatalf("apply: %v %+v", err, res)
	}
	if e.read(e.local, "doc.txt") != "cloud version!" || e.exists(e.local, "doc.local-copy.txt") {
		t.Fatalf("local after link: %v", files(t, e.local))
	}
	items := e.trashed()
	if len(items) != 1 || items[0].Path != "doc.txt" || e.read(filepath.Join(e.trash, items[0].RunID), "doc.txt") != "local version" {
		t.Fatalf("trash: %+v", items)
	}
	if !hasTransfer(res, engine.Transfer{Op: engine.OpReplaced, Path: "doc.txt", Winner: engine.SideCloud}) {
		t.Fatalf("transfers %+v", res.Transfers)
	}
}

// First sync, local newer: the cloud copy is first saved in the trash, then the
// local version is uploaded; the local file is untouched.
func TestFirstLinkLocalNewerSavesCloudThenUploads(t *testing.T) {
	e, req := firstLink(t, tNew, tOld)
	p, err := e.runner.PreviewLink(context.Background(), req)
	if err != nil || !reflect.DeepEqual(p.Replaced, []engine.Replace{{Path: "doc.txt", Newer: engine.SideLocal}}) {
		t.Fatalf("preview: %v %+v", err, p)
	}
	res, err := e.runner.ApplyLink(context.Background(), req, p)
	if err != nil || res.Outcome != engine.OK {
		t.Fatalf("apply: %v %+v", err, res)
	}
	if e.read(e.local, "doc.txt") != "local version" || e.read(e.remote, "doc.txt") != "local version" {
		t.Fatalf("sides: %q / %q", e.read(e.local, "doc.txt"), e.read(e.remote, "doc.txt"))
	}
	items := e.trashed()
	if len(items) != 1 || e.read(filepath.Join(e.trash, items[0].RunID), "doc.txt") != "cloud version!" {
		t.Fatalf("the old cloud version is not in the trash: %+v", items)
	}
}

// First sync: equal times keep both (renamed copy); a changed time after the
// check makes the preview stale; keep-both reports no replacement at all.
func TestFirstLinkTieStaleAndKeepBoth(t *testing.T) {
	e, req := firstLink(t, tOld, tOld)
	p, err := e.runner.PreviewLink(context.Background(), req)
	if err != nil || len(p.Replaced) != 0 || !reflect.DeepEqual(p.Differ, []string{"doc.txt"}) || p.LocalRenames["doc.txt"] == "" {
		t.Fatalf("tie preview: %v %+v", err, p)
	}
	// A time change after the check: the token no longer matches.
	e.touch(e.remote, "doc.txt", tNew)
	if _, err := e.runner.ApplyLink(context.Background(), req, p); !errors.Is(err, engine.ErrPreviewStale) {
		t.Fatalf("want ErrPreviewStale, got %v", err)
	}
	if e.read(e.local, "doc.txt") != "local version" || len(e.trashed()) != 0 {
		t.Fatal("a stale apply changed something")
	}
	req.KeepBoth = true
	kp, err := e.runner.PreviewLink(context.Background(), req)
	if err != nil || len(kp.Replaced) != 0 || !reflect.DeepEqual(kp.Differ, []string{"doc.txt"}) {
		t.Fatalf("keep-both preview: %v %+v", err, kp)
	}
}

// Home mode root unit (TopLevelOnly): the trash lies inside the local folder
// (~/.local/...), which the filters exclude. The loser is trashed there, the
// cloud copy is removed in the same run and the next sync is clean.
func TestNewestHomeModeRootUnit(t *testing.T) {
	e := newReal(t)
	e.trash = filepath.Join(e.local, ".local", "state", "trash")
	if err := os.WriteFile(e.filters, []byte("- /.local/**\n- /*/**\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.write(e.local, "note.txt", "base")
	e.link()
	e.write(e.local, "note.txt", "local edit")
	e.write(e.remote, "note.txt", "cloud edit!")
	e.touch(e.local, "note.txt", tOld)
	e.touch(e.remote, "note.txt", tNew)
	req := e.req(false)
	req.TopLevelOnly = true
	res, err := e.runner.Sync(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	e.want(res, engine.OK)
	if e.read(res.TrashDir, "note.txt") != "local edit" || e.exists(e.local, "note.conflict1.txt") || e.exists(e.remote, "note.conflict1.txt") {
		t.Fatalf("local %v cloud %v", files(t, e.local), files(t, e.remote))
	}
	res2, err := e.runner.Sync(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	e.want(res2, engine.OK)
	if res2.Deleted != 0 || e.read(e.local, "note.txt") != "cloud edit!" {
		t.Fatalf("next sync not clean: %d", res2.Deleted)
	}
}
