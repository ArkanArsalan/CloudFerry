package watcher

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// waitPath waits until any event for rel arrives (or fails).
func (h *harness) waitPath(rel string, d time.Duration) {
	h.t.Helper()
	timeout := time.After(d)
	for {
		if h.sawPath(rel) {
			return
		}
		select {
		case ev, ok := <-h.w.Events():
			if !ok {
				h.t.Fatalf("events closed waiting for %q", rel)
			}
			h.seen = append(h.seen, ev)
			if ev.Op == OpOverflow { // overflow is an acceptable loud signal
				h.seen = append(h.seen, Event{Path: rel})
			}
		case <-timeout:
			h.t.Fatalf("no event for %q within %v; saw %v", rel, d, h.seen)
		}
	}
}

// Risk 1: stale event for an old directory must not unwatch a new one.
func TestQARenameThenRecreate(t *testing.T) {
	h := start(t, nil)
	for i := 0; i < 50; i++ {
		a := fmt.Sprintf("a%d", i%3) // reuse names so stale paths collide
		b := fmt.Sprintf("b%d", i)
		h.mkdir(a)
		time.Sleep(20 * time.Millisecond)
		if err := os.Rename(filepath.Join(h.root, a), filepath.Join(h.root, b)); err != nil {
			t.Fatal(err)
		}
		h.mkdir(a)
		f := fmt.Sprintf("%s/f%d", a, i)
		h.write(f, "x")
		h.waitPath(f, 2*time.Second)
		// a later file, after all stale events have had time to arrive
		time.Sleep(30 * time.Millisecond)
		g := fmt.Sprintf("%s/g%d", a, i)
		h.write(g, "x")
		h.waitPath(g, 2*time.Second)
		os.RemoveAll(filepath.Join(h.root, a))
		time.Sleep(20 * time.Millisecond)
	}
}

func TestQARemoveThenRecreate(t *testing.T) {
	h := start(t, nil)
	for i := 0; i < 50; i++ {
		h.mkdir("d/sub")
		time.Sleep(20 * time.Millisecond)
		if err := os.RemoveAll(filepath.Join(h.root, "d")); err != nil {
			t.Fatal(err)
		}
		h.mkdir("d")
		f := fmt.Sprintf("d/f%d", i)
		h.write(f, "x")
		h.waitPath(f, 2*time.Second)
		time.Sleep(30 * time.Millisecond)
		g := fmt.Sprintf("d/g%d", i)
		h.write(g, "x")
		h.waitPath(g, 2*time.Second)
		os.RemoveAll(filepath.Join(h.root, "d"))
	}
}

// Risk 2: directory moved in with files is scanned; moved out goes quiet.
func TestQAMoveInAndOut(t *testing.T) {
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, "m/x/y"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(outside, "m/one"), []byte("1"), 0o644)
	os.WriteFile(filepath.Join(outside, "m/x/y/two"), []byte("2"), 0o644)
	h := start(t, nil)
	if err := os.Rename(filepath.Join(outside, "m"), filepath.Join(h.root, "m")); err != nil {
		t.Skip("cross-device rename not possible: ", err)
	}
	h.expect(OpCreate, "m/one", time.Second)
	h.expect(OpCreate, "m/x/y/two", time.Second)
	// now move out
	if err := os.Rename(filepath.Join(h.root, "m"), filepath.Join(outside, "m2")); err != nil {
		t.Fatal(err)
	}
	h.expect(OpRemove, "m", time.Second)
	time.Sleep(100 * time.Millisecond)
	os.WriteFile(filepath.Join(outside, "m2/x/y/three"), []byte("3"), 0o644)
	time.Sleep(200 * time.Millisecond)
	for {
		select {
		case ev := <-h.w.Events():
			if ev.Op == OpRemove && ev.Path == "m" {
				continue // duplicate remove (parent + self event) is harmless
			}
			t.Fatalf("unexpected event after move-out: %+v", ev)
		default:
			return
		}
	}
}

// Risk 3: deep tree + many files created at once.
func TestQADeepBurst(t *testing.T) {
	h := start(t, nil)
	h.mkdir("a/b/c/d/e")
	dirs := []string{"a", "a/b", "a/b/c", "a/b/c/d", "a/b/c/d/e"}
	want := map[string]bool{}
	for _, d := range dirs {
		for i := 0; i < 40; i++ {
			p := fmt.Sprintf("%s/f%d", d, i)
			h.write(p, "x")
			want[p] = true
		}
	}
	deadline := time.After(5 * time.Second)
	for len(want) > 0 {
		select {
		case ev := <-h.w.Events():
			if ev.Op == OpOverflow {
				return // loud, acceptable
			}
			delete(want, ev.Path)
		case <-deadline:
			t.Fatalf("%d files never reported, e.g. %v", len(want), firstKey(want))
		}
	}
}

func firstKey(m map[string]bool) string {
	for k := range m {
		return k
	}
	return ""
}

// Risk 4: a slow consumer loses nothing (sends block, bounded by buffer).
func TestQASlowConsumerNoLoss(t *testing.T) {
	h := start(t, nil)
	n := eventBuffer*2 + 200
	for i := 0; i < n; i++ {
		h.write(fmt.Sprintf("f%d", i), "x")
	}
	time.Sleep(500 * time.Millisecond) // consumer not reading meanwhile
	got := map[string]bool{}
	deadline := time.After(10 * time.Second)
	for len(got) < n {
		select {
		case ev := <-h.w.Events():
			if ev.Op == OpOverflow {
				return
			}
			got[ev.Path] = true
		case <-deadline:
			t.Fatalf("got %d of %d", len(got), n)
		}
	}
}

// Risk 6: Run returns promptly on cancel while emit is blocked.
func TestQACancelWhileBlocked(t *testing.T) {
	root := t.TempDir()
	w, err := New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	time.Sleep(100 * time.Millisecond)
	for i := 0; i < eventBuffer+500; i++ {
		os.WriteFile(filepath.Join(root, fmt.Sprintf("f%d", i)), nil, 0o644)
	}
	time.Sleep(300 * time.Millisecond) // buffer full, emit blocked
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancel while emit blocked")
	}
}

// Risk 5: documents current behaviour for an unreadable subdirectory.
func TestQAUnreadableSubdir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	root := t.TempDir()
	bad := filepath.Join(root, "locked")
	os.Mkdir(bad, 0o755)
	os.Mkdir(filepath.Join(root, "ok"), 0o755)
	os.Chmod(bad, 0)
	t.Cleanup(func() { os.Chmod(bad, 0o755) })
	w, _ := New(root, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	select {
	case err := <-done:
		t.Logf("Run stopped on unreadable dir (current behaviour): %v", err)
	case <-time.After(300 * time.Millisecond):
		t.Log("Run kept going")
	}
}
