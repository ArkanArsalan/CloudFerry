package filestatus

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/homemap"
	"github.com/ArkanArsalan/CloudFerry/internal/journal"
)

func newTracker(t *testing.T, mod func(*Config)) (*Tracker, string) {
	root := t.TempDir()
	cfg := Config{Roots: []string{root}, Exclude: []string{filepath.Join(root, ".cf")}, Ignore: []string{".DS_Store", "*.tmp"}}
	if mod != nil {
		mod(&cfg)
	}
	return New(cfg), root
}

func state(t *testing.T, tr *Tracker, root, rel string) string {
	t.Helper()
	return Query([]*Tracker{tr}, []string{filepath.Join(root, rel)})[0]
}

func TestPrecedenceAndRollup(t *testing.T) {
	tr, root := newTracker(t, nil)
	tr.Note(1, "d/sub/a.txt")
	tr.SetErrors([]string{"d/sub/a.txt"})
	tr.AddConflict("d/b.txt", "d/b.conflict1.txt")
	tr.Note(2, "x.tmp", "e/c.txt")
	want := map[string]string{
		"d/sub/a.txt":       Error,    // error beats pending
		"d/sub":             Error,    // folders: worst of the children
		"d":                 Error,    // error below beats the conflict below
		"":                  Error,    // the pair folder itself
		"d/b.txt":           Conflict, // the original
		"d/b.conflict1.txt": Conflict, // and the copy
		"e":                 Pending,
		"e/c.txt":           Pending,
		"x.tmp":             Ignored, // ignored beats pending
		"f/other.txt":       Synced,
		"../outside.txt":    Outside,
		".cf/state.json":    Outside, // CloudFerry's own directory
	}
	for rel, w := range want {
		if got := state(t, tr, root, rel); got != w {
			t.Errorf("%q = %s, want %s", rel, got, w)
		}
	}
	tr.SetErrors(nil)
	if got := state(t, tr, root, "d"); got != Conflict {
		t.Errorf("d after the error cleared = %s, want conflict", got)
	}
	tr.RemoveConflict("d/b.conflict1.txt")
	if got := state(t, tr, root, "d"); got != Pending {
		t.Errorf("d after the conflict was resolved = %s, want pending", got)
	}
}

func TestPendingSyncingSyncedAcrossARun(t *testing.T) {
	tr, root := newTracker(t, nil)
	tr.Note(1, "a.txt")
	if got := state(t, tr, root, "a.txt"); got != Pending {
		t.Fatalf("after a change: %s", got)
	}
	tr.SetSyncing(true)
	if got := state(t, tr, root, "a.txt"); got != Syncing {
		t.Fatalf("during the run: %s", got)
	}
	tr.Note(3, "b.txt") // changed during the run: after the mark
	tr.Acked(2)
	tr.SetSyncing(false)
	if a, b := state(t, tr, root, "a.txt"), state(t, tr, root, "b.txt"); a != Synced || b != Pending {
		t.Fatalf("after the ack: a=%s b=%s", a, b)
	}
	tr.Note(2, "late.txt") // an Append that returned after the ack: stale
	if got := state(t, tr, root, "late.txt"); got != Synced {
		t.Errorf("stale note = %s", got)
	}
	tr.Note(4, "") // overflow: everything is unknown until acked
	if got := state(t, tr, root, "any/where"); got != Pending {
		t.Errorf("overflow: %s", got)
	}
	tr.Acked(4)
	if got := state(t, tr, root, "any/where"); got != Synced {
		t.Errorf("after the overflow ack: %s", got)
	}
}

func TestJournalWrapper(t *testing.T) {
	jr, err := journal.Open(filepath.Join(t.TempDir(), "j.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer jr.Close()
	tr, root := newTracker(t, nil)
	w := Wrap(jr, tr)
	if _, err := w.Append(journal.Entry{Op: journal.OpRename, Path: "new.txt", OldPath: "old.txt", Time: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if a, b := state(t, tr, root, "new.txt"), state(t, tr, root, "old.txt"); a != Pending || b != Pending {
		t.Fatalf("rename: %s %s", a, b)
	}
	if err := w.Ack(w.Mark()); err != nil {
		t.Fatal(err)
	}
	if got := state(t, tr, root, "new.txt"); got != Synced {
		t.Errorf("after ack: %s", got)
	}
}

func TestOffFoldersInUnitsMode(t *testing.T) {
	var uv *UnitsView
	tr, root := newTracker(t, func(c *Config) { c.Units = func() *UnitsView { return uv } })
	if err := os.MkdirAll(filepath.Join(root, "Newdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root, "top.txt"), nil, 0o644)
	if got := state(t, tr, root, "Photos/a.jpg"); got != Synced {
		t.Fatalf("whole mode: %s", got)
	}
	uv = &UnitsView{On: map[string]bool{"Docs": true}, Known: map[string]bool{"Docs": true, "Photos": true}}
	tr.Note(1, "Photos/a.jpg", "Docs/b.txt")
	for rel, w := range map[string]string{
		"Photos": Off, "Photos/a.jpg": Off, // off beats pending
		"Newdir": Off, "Newdir/x": Off, // a new folder counts as off
		"Docs/b.txt": Pending, "top.txt": Synced, "": Pending,
	} {
		if got := state(t, tr, root, rel); got != w {
			t.Errorf("%q = %s, want %s", rel, got, w)
		}
	}
}

func TestFilesEventCoalescing(t *testing.T) {
	var mu sync.Mutex
	var events [][]string
	var alls []bool
	tr, root := newTracker(t, func(c *Config) {
		c.Delay = 50 * time.Millisecond
		c.Emit = func(p []string, all bool) {
			mu.Lock()
			events, alls = append(events, p), append(alls, all)
			mu.Unlock()
		}
	})
	start := time.Now()
	for i := 0; i < 20; i++ { // a burst
		tr.Note(uint64(i+1), fmt.Sprintf("d/f%d.txt", i%2))
	}
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	if len(events) != 1 {
		t.Fatalf("burst gave %d events, want 1", len(events))
	}
	got := slices.Clone(events[0])
	mu.Unlock()
	slices.Sort(got)
	want := []string{root, filepath.Join(root, "d"), filepath.Join(root, "d/f0.txt"), filepath.Join(root, "d/f1.txt")}
	slices.Sort(want)
	if !slices.Equal(got, want) || time.Since(start) > 500*time.Millisecond {
		t.Errorf("paths = %v, want %v", got, want)
	}
	for i := 0; i < MaxEventPaths+1; i++ { // too many to list
		tr.Note(uint64(100+i), fmt.Sprintf("many/%d", i))
	}
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 2 || !alls[1] || len(events[1]) != 0 {
		t.Errorf("large change: events=%d alls=%v", len(events), alls)
	}
}

func TestBatchOf1000IsFast(t *testing.T) {
	tr, root := newTracker(t, nil)
	var paths []string
	for i := 0; i < 20000; i++ {
		tr.Note(uint64(i+1), fmt.Sprintf("dir%d/sub/file%d.txt", i%50, i))
	}
	for i := 0; i < 1000; i++ {
		paths = append(paths, filepath.Join(root, fmt.Sprintf("dir%d/sub/file%d.txt", i%50, i)))
	}
	start := time.Now()
	res := Query([]*Tracker{tr}, paths)
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Errorf("1000 paths took %v, want < 50ms", d)
	}
	if res[0] != Pending {
		t.Errorf("state = %s", res[0])
	}
}

func TestSetErrorsMarksExactlyThoseFiles(t *testing.T) {
	tr, root := newTracker(t, nil)
	tr.SetErrors([]string{"d/bad.txt"})
	for rel, w := range map[string]string{"d/bad.txt": Error, "d": Error, "d/good.txt": Synced, "Failed to copy": Synced} {
		if got := state(t, tr, root, rel); got != w {
			t.Errorf("%q = %s, want %s", rel, got, w)
		}
	}
}

// Home mode (D-048): only switched-on home folders and visible top-level files
// are inside; everything else in ~ (hidden, other folders, ~ itself) is outside.
func TestHomeModeInsideAndOutside(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Docs"), 0o755)
	os.MkdirAll(filepath.Join(root, "Other"), 0o755)
	os.WriteFile(filepath.Join(root, "top.txt"), nil, 0o644)
	uv := &UnitsView{On: map[string]bool{"Docs": true}, Known: map[string]bool{"Docs": true}}
	tr := New(Config{Roots: []string{root}, HomeMode: true, Units: func() *UnitsView { return uv },
		Mounts: func() homemap.Mounts { return homemap.Mounts{"Docs": filepath.Join(root, "Docs")} }})
	want := map[string]string{"Docs/a.txt": Synced, "Docs": Synced, "top.txt": Off, "Other": Outside, "Other/x": Outside,
		".bashrc": Outside, ".ssh/id": Outside, "": Outside}
	check := func() {
		for rel, w := range want {
			if got := state(t, tr, root, rel); got != w {
				t.Errorf("%q: %s, want %s", rel, got, w)
			}
		}
	}
	check()
	uv.RootOn, want["top.txt"] = true, Synced
	check()
}
