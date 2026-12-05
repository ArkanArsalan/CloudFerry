package watcher

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

type harness struct {
	t      *testing.T
	w      *Watcher
	root   string
	cancel context.CancelFunc
	done   chan error
	seen   []Event
}

func start(t *testing.T, ignore []string) *harness {
	t.Helper()
	root := filepath.Join(t.TempDir(), "root")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return startAt(t, root, ignore)
}

func startAt(t *testing.T, root string, ignore []string) *harness {
	t.Helper()
	w, err := New(root, ignore)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &harness{t: t, w: w, root: root, cancel: cancel, done: make(chan error, 1)}
	go func() { h.done <- w.Run(ctx) }()
	t.Cleanup(cancel)
	time.Sleep(100 * time.Millisecond) // let the initial walk finish
	return h
}

func (h *harness) write(rel, data string) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.root, filepath.FromSlash(rel)), []byte(data), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) mkdir(rel string) {
	h.t.Helper()
	if err := os.MkdirAll(filepath.Join(h.root, filepath.FromSlash(rel)), 0o755); err != nil {
		h.t.Fatal(err)
	}
}

// expect waits up to d for an event with the given op and path.
func (h *harness) expect(op Op, rel string, d time.Duration) {
	h.t.Helper()
	timeout := time.After(d)
	for {
		select {
		case ev, ok := <-h.w.Events():
			if !ok {
				h.t.Fatalf("events closed while waiting for %s %q", op, rel)
			}
			h.seen = append(h.seen, ev)
			if ev.Op == op && ev.Path == rel {
				return
			}
		case <-timeout:
			h.t.Fatalf("no %s event for %q within %v; saw %v", op, rel, d, h.seen)
		}
	}
}

func (h *harness) sawPath(rel string) bool {
	for _, ev := range h.seen {
		if ev.Path == rel {
			return true
		}
	}
	return false
}

func TestBasicOps(t *testing.T) {
	h := start(t, nil)
	h.mkdir("sub")
	h.expect(OpCreate, "sub", 2*time.Second)
	for _, p := range []string{"f.txt", "sub/g.txt"} {
		h.write(p, "x")
		h.expect(OpCreate, p, 2*time.Second)
		h.write(p, "more")
		h.expect(OpWrite, p, 2*time.Second)
		if err := os.Remove(filepath.Join(h.root, p)); err != nil {
			t.Fatal(err)
		}
		h.expect(OpRemove, p, 2*time.Second)
	}
}

func TestDeepNewDirectory(t *testing.T) {
	h := start(t, nil)
	h.mkdir("a/b/c/d/e")
	h.write("a/b/c/d/e/f.txt", "x")
	h.expect(OpCreate, "a/b/c/d/e/f.txt", time.Second)
}

func TestFileRightAfterMkdir(t *testing.T) {
	h := start(t, nil)
	h.mkdir("n")
	h.write("n/f", "x")
	h.expect(OpCreate, "n/f", time.Second)
}

func TestDirectoryRename(t *testing.T) {
	h := start(t, nil)
	h.mkdir("d1")
	h.write("d1/f", "x")
	h.expect(OpCreate, "d1/f", 2*time.Second)
	if err := os.Rename(filepath.Join(h.root, "d1"), filepath.Join(h.root, "d2")); err != nil {
		t.Fatal(err)
	}
	h.expect(OpRemove, "d1", 2*time.Second)
	h.expect(OpCreate, "d2", 2*time.Second)
	h.expect(OpCreate, "d2/f", 2*time.Second)
	time.Sleep(100 * time.Millisecond)
	h.write("d2/g", "x")
	h.expect(OpCreate, "d2/g", 2*time.Second)
	h.mkdir("d1")
	h.expect(OpCreate, "d1", 2*time.Second)
	h.write("d1/h", "x")
	h.expect(OpCreate, "d1/h", 2*time.Second)
}

func TestIgnore(t *testing.T) {
	h := start(t, []string{"*.swp", "cache"})
	h.mkdir("cache/deep")
	h.write("cache/f", "x")
	h.write("cache/deep/f", "x")
	h.write("a.swp", "x")
	h.mkdir("ok")
	h.write("ok/f.swp", "x")
	h.write("ok/real", "x")
	h.expect(OpCreate, "ok/real", 2*time.Second)
	time.Sleep(200 * time.Millisecond)
	for {
		select {
		case ev := <-h.w.Events():
			h.seen = append(h.seen, ev)
			continue
		default:
		}
		break
	}
	for _, p := range []string{"cache", "cache/f", "cache/deep/f", "a.swp", "ok/f.swp"} {
		if h.sawPath(p) {
			t.Errorf("event for ignored path %q: %v", p, h.seen)
		}
	}
}

func TestBadPattern(t *testing.T) {
	if _, err := New(t.TempDir(), []string{"["}); err == nil {
		t.Error("bad pattern accepted")
	}
	if _, err := New(filepath.Join(t.TempDir(), "missing"), nil); err == nil {
		t.Error("missing root accepted")
	}
}

func TestSymlinkNotFollowed(t *testing.T) {
	outside := t.TempDir()
	root := filepath.Join(t.TempDir(), "root")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skip("symlinks unavailable")
	}
	h := startAt(t, root, nil)
	if err := os.WriteFile(filepath.Join(outside, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.write("sentinel", "x")
	h.expect(OpCreate, "sentinel", 2*time.Second)
	time.Sleep(200 * time.Millisecond)
	for len(h.w.Events()) > 0 {
		h.seen = append(h.seen, <-h.w.Events())
	}
	if h.sawPath("link/f") {
		t.Errorf("symlink was followed: %v", h.seen)
	}
	if len(h.w.Skipped()) != 0 {
		t.Errorf("unexpected skipped: %v", h.w.Skipped())
	}
}

func TestOverflowReported(t *testing.T) {
	root := t.TempDir()
	w, err := New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.handleError(context.Background(), fsnotify.ErrEventOverflow)
	select {
	case ev := <-w.Events():
		if ev.Op != OpOverflow || ev.Path != "" {
			t.Errorf("got %+v", ev)
		}
	default:
		t.Fatal("no overflow event")
	}
	if len(w.Events()) != 0 {
		t.Error("more than one event")
	}
}

func TestOverflowThroughLoop(t *testing.T) {
	w, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errs := make(chan error, 1)
	errs <- fsnotify.ErrEventOverflow
	go func() { _ = w.loop(ctx, make(chan fsnotify.Event), errs) }()
	select {
	case ev := <-w.Events():
		if ev.Op != OpOverflow {
			t.Errorf("got %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no overflow event")
	}
	cancel()
}

func TestRootRemoved(t *testing.T) {
	h := start(t, nil)
	if err := os.RemoveAll(h.root); err != nil {
		t.Fatal(err)
	}
	h.expect(OpOverflow, "", 2*time.Second)
	select {
	case err := <-h.done:
		if err == nil {
			t.Error("Run returned nil after root removal")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return")
	}
}

func TestCancelNoLeak(t *testing.T) {
	before := runtime.NumGoroutine()
	h := start(t, nil)
	h.mkdir("a/b")
	h.cancel()
	select {
	case err := <-h.done:
		if err != nil {
			t.Errorf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		for range h.w.Events() { // drains; ends because the channel is closed
		}
		if runtime.NumGoroutine() <= before {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("goroutines: before %d, after %d", before, runtime.NumGoroutine())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestManyDirectories(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	root := filepath.Join(t.TempDir(), "root")
	for i := 0; i < 100; i++ {
		for j := 0; j < 100; j++ {
			if err := os.MkdirAll(filepath.Join(root, "d"+itoa(i), "s"+itoa(j)), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	w, err := New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	// The initial walk sends no events and takes as long as the machine needs,
	// so recreate the file until the watch on its folder reports it.
	file := filepath.Join(root, "d99", "s99", "f")
	retry := time.NewTicker(200 * time.Millisecond)
	defer retry.Stop()
	timeout := time.After(60 * time.Second)
	for {
		select {
		case err := <-done:
			t.Fatalf("Run failed: %v", err)
		case <-retry.C:
			os.Remove(file)
			if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		case ev := <-w.Events():
			if ev.Op == OpOverflow {
				t.Fatal("overflow")
			}
			if ev.Op == OpCreate && ev.Path == "d99/s99/f" {
				return
			}
		case <-timeout:
			t.Fatal("no event")
		}
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	s := ""
	for ; i > 0; i /= 10 {
		s = string(rune('0'+i%10)) + s
	}
	return s
}

func TestUnreadableDirNotFatal(t *testing.T) {
	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("needs a non-root unix user")
	}
	root := filepath.Join(t.TempDir(), "root")
	locked := filepath.Join(root, "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "ok"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	h := startAt(t, root, nil)
	h.expect(OpOverflow, "", 2*time.Second)
	if u := h.w.Unreadable(); len(u) != 1 || u[0] != "locked" {
		t.Fatalf("Unreadable = %v", u)
	}
	if h.w.LastError() == "" {
		t.Fatal("LastError empty")
	}
	h.write("ok/f", "x")
	h.expect(OpCreate, "ok/f", 2*time.Second)
	select {
	case err := <-h.done:
		t.Fatalf("Run returned: %v", err)
	default:
	}
}

// A shallow watcher (home mode, D-048) reports the entries directly in the
// root, tells that a folder was created, and never looks inside a folder.
func TestShallowWatcher(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	os.MkdirAll(filepath.Join(root, "old"), 0o755)
	w, err := NewShallow(root, []string{".*"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)
	time.Sleep(200 * time.Millisecond)
	os.WriteFile(filepath.Join(root, "old", "inside.txt"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, ".hidden"), []byte("x"), 0o644)
	os.Mkdir(filepath.Join(root, "newdir"), 0o755)
	time.Sleep(200 * time.Millisecond)
	os.WriteFile(filepath.Join(root, "newdir", "deep.txt"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, "top.txt"), []byte("x"), 0o644)
	got := map[string]bool{}
	deadline := time.After(3 * time.Second)
loop:
	for {
		select {
		case ev := <-w.Events():
			got[ev.Path] = true
			if got["top.txt"] {
				break loop
			}
		case <-deadline:
			t.Fatalf("no event for top.txt: %v", got)
		}
	}
	time.Sleep(200 * time.Millisecond)
	for len(w.Events()) > 0 {
		got[(<-w.Events()).Path] = true
	}
	if !got["newdir"] || !got["top.txt"] || got["old/inside.txt"] || got[".hidden"] || got["newdir/deep.txt"] {
		t.Fatalf("events: %v", got)
	}
}
