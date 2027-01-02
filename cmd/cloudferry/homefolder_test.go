package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/filestatus"
	"github.com/ArkanArsalan/CloudFerry/internal/history"
	"github.com/ArkanArsalan/CloudFerry/internal/homemap"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

// SAFETY: a fake HOME and pair state in temp dirs; no rclone, no remotes.

// homeRig is a pair state dir with one switched-on home folder (~/Documents)
// in a fake home.
type homeRig struct {
	home, docs, workDir, local, trashRoot string
	homes                                 *homeMounts
}

func newHomeRig(t *testing.T) *homeRig {
	t.Helper()
	root := t.TempDir()
	r := &homeRig{home: filepath.Join(root, "home"), workDir: filepath.Join(root, "work"), trashRoot: filepath.Join(root, "trash")}
	r.docs, r.local = filepath.Join(r.home, "Documents"), filepath.Join(r.home, "Fedora Link")
	for _, d := range []string{r.docs, r.local, filepath.Join(r.home, "Other")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.setUnits(t, true)
	return r
}

func (r *homeRig) setUnits(t *testing.T, on bool) {
	t.Helper()
	st := units.State{Mode: units.ModeUnits, Root: units.Unit{On: true, Linked: true},
		Units: []units.Unit{{Folder: "Documents", ID: units.FolderID("Documents"), Home: r.docs, On: on, Linked: on}}}
	if err := (units.Store{Dir: r.workDir}).Save(st); err != nil {
		t.Fatal(err)
	}
	if r.homes == nil {
		r.homes = newHomeMounts(r.workDir)
	}
	r.homes.Reload()
}

func (r *homeRig) check(_, name string) (string, error) {
	if name != "Documents" {
		return "", errors.New("not a home folder")
	}
	return r.docs, nil
}

// Points 2 and "outside": status of paths under a home folder, and of the rest of ~.
func TestHomeFolderFileStatus(t *testing.T) {
	r := newHomeRig(t)
	tr := filestatus.New(filestatus.Config{Roots: []string{r.local}, Mounts: r.homes.Get,
		Units: func() *filestatus.UnitsView { return unitsView(r.workDir) }})
	f := filepath.Join(r.docs, "sub", "a.txt")
	q := func(p string) string { return filestatus.Query([]*filestatus.Tracker{tr}, []string{p})[0] }

	if got := q(f); got != filestatus.Synced {
		t.Errorf("clean file in a home folder = %s", got)
	}
	tr.Note(1, "Documents/sub/a.txt")
	if got := q(f); got != filestatus.Pending {
		t.Errorf("pending = %s", got)
	}
	tr.SetSyncing(true)
	if got := q(r.docs); got != filestatus.Syncing {
		t.Errorf("the home folder itself while a file syncs = %s", got)
	}
	tr.SetSyncing(false)
	tr.Acked(1)
	tr.SetErrors([]string{"Documents/sub/a.txt"})
	if got := q(f); got != filestatus.Error {
		t.Errorf("error = %s", got)
	}
	tr.SetErrors(nil)
	tr.AddConflict("Documents/sub/a.txt", "Documents/sub/a.conflict1.txt")
	if got := q(filepath.Join(r.docs, "sub", "a.conflict1.txt")); got != filestatus.Conflict {
		t.Errorf("conflict copy = %s", got)
	}
	// ~ outside the home folders is outside; so is a stray ~/Fedora Link/Documents shadowed by the home folder.
	for _, p := range []string{filepath.Join(r.home, "Other", "x"), filepath.Join(r.home, "notes.txt"), filepath.Join(r.local, "Documents", "x")} {
		if got := q(p); got != filestatus.Outside {
			t.Errorf("%s = %s, want outside", p, got)
		}
	}
	// Switched off: the folder is no longer a mount, so it is outside again.
	r.setUnits(t, false)
	if got := q(f); got != filestatus.Outside {
		t.Errorf("after switch-off = %s", got)
	}
}

// Point 1: a watcher per home folder; events are "<name>/..." and follow the switches.
func TestHomeWatchFeedsPrefixedEventsAndFollowsSwitches(t *testing.T) {
	r := newHomeRig(t)
	main := make(chan watcher.Event)
	hw := newHomeWatch(r.homes, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), "p")
	out := hw.wrap(main)
	ctx, cancel := context.WithCancel(context.Background())
	hw.begin(ctx)

	// The watcher starts asynchronously: keep touching the file until its event shows up.
	expect := func(path string) {
		t.Helper()
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for end := time.After(5 * time.Second); ; {
			select {
			case <-tick.C:
				write(t, filepath.Join(r.home, filepath.FromSlash(path)), "x")
			case ev, ok := <-out:
				if !ok {
					t.Fatal("event stream closed")
				}
				if ev.Path == path {
					return
				}
			case <-end:
				t.Fatalf("no event for %s", path)
			}
		}
	}
	expect("Documents/new.txt")

	r.setUnits(t, false) // switched off: its watcher stops
	hw.reconcile()
	time.Sleep(200 * time.Millisecond)
	for drained := false; !drained; { // events from before the switch-off
		select {
		case <-out:
		default:
			drained = true
		}
	}
	write(t, filepath.Join(r.docs, "after-off.txt"), "x")
	select {
	case ev := <-out:
		t.Errorf("event after switch-off: %+v", ev)
	case <-time.After(300 * time.Millisecond):
	}

	r.setUnits(t, true) // switched on again: watching resumes
	hw.reconcile()
	time.Sleep(100 * time.Millisecond)
	expect("Documents/again.txt")

	cancel()
	close(main)
	select {
	case _, ok := <-out:
		for ok {
			_, ok = <-out
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the merged stream did not close")
	}
}

// Point 3: conflicts inside a home folder are listed, resolve works on them,
// and what resolve trashes restores into the home folder.
func TestHomeFolderConflictResolveAndRestore(t *testing.T) {
	r := newHomeRig(t)
	b, _, _ := conflictRig(t)
	d := b.ds[0]
	d.pair = config.Pair{Name: "p", Local: r.local}
	d.trashRoot, d.workDir, d.homes = r.trashRoot, r.workDir, r.homes
	b.check = func(config.Pair) (string, []string) { return r.local, nil }
	b.homeCheck = r.check
	hist, err := history.Open(filepath.Join(t.TempDir(), "h.db"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()
	b.hist = hist

	os.MkdirAll(filepath.Join(r.docs, "sub"), 0o755)
	orig, cp := filepath.Join(r.docs, "sub", "a.txt"), filepath.Join(r.docs, "sub", "a.conflict1.txt")
	write(t, orig, "mine")
	write(t, cp, "theirs")
	hist.Add(history.Entry{Pair: "p", Kind: history.KindConflict, Path: "Documents/sub/a.txt", Message: "Documents/sub/a.conflict1.txt", Time: time.Now()})
	if cs, err := b.Conflicts("p"); err != nil || len(cs) != 1 || cs[0].CopySize != 6 || cs[0].OriginalSize != 4 {
		t.Fatalf("conflicts in a home folder: %+v, %v", cs, err)
	}
	req := api.ResolveRequest{Pair: "p", Path: "Documents/sub/a.txt", Copy: "Documents/sub/a.conflict1.txt", Keep: api.KeepOriginal}
	if err := b.ResolveConflict(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(cp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the copy is still in the home folder: %v", err)
	}
	items, _ := trash.Trash{Root: r.trashRoot}.List()
	if len(items) != 1 || items[0].Path != "Documents/sub/a.conflict1.txt" {
		t.Fatalf("trash = %+v", items)
	}
	// Point 5 through the API: it comes back into the home folder, never under the pair's local folder.
	as, err := b.RestoreTrash("p", items[0].RunID, items[0].Path)
	if err != nil || as != cp {
		t.Fatalf("restored to %q, %v; want %s", as, err, cp)
	}
	if _, err := os.Lstat(filepath.Join(r.local, "Documents")); err == nil {
		t.Error("restore created <pairLocal>/Documents")
	}
}

// Point 5: the restore root. Entries without a marker keep restoring under the pair folder.
func TestRestoreRoot(t *testing.T) {
	r := newHomeRig(t)
	run := "20260101T000000Z-1"
	old := trash.Item{RunID: run, Path: "Documents/a.txt"}
	if got, err := restoreRoot(r.trashRoot, r.workDir, r.local, old, r.check); err != nil || got != r.local {
		t.Fatalf("an entry without a marker: %q, %v", got, err)
	}
	if err := units.MarkHomeRun(r.trashRoot, run, "Documents", r.docs); err != nil {
		t.Fatal(err)
	}
	if got, err := restoreRoot(r.trashRoot, r.workDir, r.local, old, r.check); err != nil || got != r.home {
		t.Fatalf("a home entry: %q, %v (want %s)", got, err, r.home)
	}
	// The home folder now resolves elsewhere: refuse, never write there.
	moved := func(string, string) (string, error) { return filepath.Join(r.home, "Other"), nil }
	if got, err := restoreRoot(r.trashRoot, r.workDir, r.local, old, moved); err == nil {
		t.Errorf("restore went ahead into %q", got)
	}
	if _, err := restoreRoot(r.trashRoot, r.workDir, r.local, old, nil); err == nil {
		t.Error("restore went ahead without a path check")
	}
}

// Point 4: the NFC/NFD scan covers home folders, at start and for changes in them.
func TestNameClashHomeFolder(t *testing.T) {
	r := newHomeRig(t)
	for _, n := range []string{nfcName, nfdName} {
		write(t, filepath.Join(r.docs, n), "x")
	}
	var warns []string
	nc := newNameClashes(r.local, func(dir, name string) { warns = append(warns, dir) }, nil)
	nc.mounts = r.homes.Get
	nc.ScanHome(context.Background(), "Documents", r.docs, nil, scanMaxDirs, time.Minute)
	if len(warns) != 1 || warns[0] != "Documents" {
		t.Fatalf("warnings = %v", warns)
	}
	if ps := nc.Paths(); len(ps) != 2 || ps[0][:10] != "Documents/" {
		t.Errorf("clashing paths = %v", ps)
	}
	// A change event inside the home folder is checked there.
	os.MkdirAll(filepath.Join(r.docs, "sub"), 0o755)
	write(t, filepath.Join(r.docs, "sub", nfcName), "x")
	write(t, filepath.Join(r.docs, "sub", nfdName), "x")
	nc.Check("Documents/sub/" + nfdName)
	if len(nc.Paths()) != 4 {
		t.Errorf("paths after an event = %v", nc.Paths())
	}
}

func TestHomemapPaths(t *testing.T) {
	m := homemap.Mounts{"Documents": filepath.FromSlash("/home/u/Documents")}
	for abs, want := range map[string]string{filepath.FromSlash("/home/u/Documents"): "Documents", filepath.FromSlash("/home/u/Documents/a/b.txt"): "Documents/a/b.txt"} {
		if rel, ok := m.Rel(abs); !ok || rel != want {
			t.Errorf("Rel(%s) = %q %v", abs, rel, ok)
		}
		if back, ok := m.Abs(want); !ok || back != abs {
			t.Errorf("Abs(%s) = %q %v", want, back, ok)
		}
	}
	for _, abs := range []string{filepath.FromSlash("/home/u/Documentsx/a"), filepath.FromSlash("/home/u/a.txt"), filepath.FromSlash("/home/u")} {
		if _, ok := m.Rel(abs); ok {
			t.Errorf("Rel(%s) is inside a home folder", abs)
		}
	}
	if _, ok := m.Abs("Documents/../.ssh/id"); ok {
		t.Error("Abs left the home folder")
	}
}
