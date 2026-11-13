package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"testing"
)

type fakeBackend struct {
	mu    sync.Mutex
	pairs map[string]*Pair
	syncs []string
}

func newFake() *fakeBackend {
	return &fakeBackend{pairs: map[string]*Pair{"t": {Name: "t", State: "idle", Linked: true}}}
}

func (f *fakeBackend) Status() Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return Status{Pairs: []Pair{*f.pairs["t"]}}
}
func (f *fakeBackend) Pair(n string) (Pair, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pairs[n]
	if !ok {
		return Pair{}, false
	}
	return *p, true
}
func (f *fakeBackend) SyncNow(n string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.pairs[n]; !ok {
		return fmt.Errorf("%w: no pair %q", ErrNotFound, n)
	}
	f.syncs = append(f.syncs, n)
	return nil
}
func (f *fakeBackend) SyncAll() { _ = f.SyncNow("t") }
func (f *fakeBackend) set(n string, paused bool) (Pair, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pairs[n]
	if !ok {
		return Pair{}, fmt.Errorf("%w: no pair %q", ErrNotFound, n)
	}
	p.Paused, p.State = paused, "idle"
	if paused {
		p.State = "paused"
	}
	return *p, nil
}
func (f *fakeBackend) Pause(n string) (Pair, error)  { return f.set(n, true) }
func (f *fakeBackend) Resume(n string) (Pair, error) { return f.set(n, false) }
func (f *fakeBackend) ConfirmDeletes(n string) error {
	return fmt.Errorf("%w: not blocked", ErrConflict)
}

// start serves b on a socket in a fresh temp dir and returns a stop func that
// waits for Serve to return.
func start(t *testing.T, path string, b Backend) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	ln, err := Listen(path)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	go func() { done <- ServeListener(ctx, ln, b) }()
	var once sync.Once
	var res error
	stop = func() error {
		once.Do(func() { cancel(); res = <-done })
		return res
	}
	t.Cleanup(func() { _ = stop() })
	return stop
}

func TestRoundTripAndContract(t *testing.T) {
	f := newFake()
	c := &Client{SocketPath: SocketPath(t.TempDir())}
	start(t, c.SocketPath, f)

	if h, err := c.Health(); err != nil || h.PID != os.Getpid() {
		t.Fatalf("health: %+v %v", h, err)
	}
	st, err := c.Status()
	if err != nil || len(st.Pairs) != 1 || st.Daemon.PID != os.Getpid() || st.Daemon.Started.IsZero() {
		t.Fatalf("status: %+v %v", st, err)
	}
	if p, err := c.Pair("t"); err != nil || p.Name != "t" {
		t.Fatalf("pair: %+v %v", p, err)
	}
	if err := c.Sync("t"); err != nil {
		t.Fatal(err)
	}
	if err := c.SyncAll(); err != nil {
		t.Fatal(err)
	}
	if len(f.syncs) != 2 {
		t.Fatalf("syncs %v", f.syncs)
	}
	if p, err := c.Pause("t"); err != nil || !p.Paused || p.State != "paused" {
		t.Fatalf("pause: %+v %v", p, err)
	}
	if p, err := c.Resume("t"); err != nil || p.Paused {
		t.Fatalf("resume: %+v %v", p, err)
	}
	if _, err := c.Pair("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown pair: %v", err)
	}
	if err := c.Sync("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("sync unknown pair: %v", err)
	}
	if err := c.ConfirmDeletes("t"); !errors.Is(err, ErrConflict) {
		t.Errorf("confirm: %v", err)
	}
	var ae *APIError
	if err := c.do("GET", "/v1/other", nil); !errors.As(err, &ae) || ae.Code != CodeNotFound || ae.HTTPStatus != 404 {
		t.Errorf("unknown path: %v", err)
	}
	if err := (&Client{SocketPath: filepath.Join(t.TempDir(), "x.sock")}).Sync("t"); !errors.Is(err, ErrNoDaemon) {
		t.Errorf("no daemon: %v", err)
	}

	// The key set of Pair is the one in docs/API.md.
	b, _ := json.Marshal(Pair{})
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	var got []string
	for k := range m {
		got = append(got, k)
	}
	want := []string{"name", "local", "remote", "provider", "linked", "paused", "state", "reason", "outcome",
		"last_sync", "last_attempt", "next_retry", "pending", "conflicts", "would_delete", "skipped", "unreadable", "web_url", "auth_help"}
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Pair keys\n got %v\nwant %v", got, want)
	}
}

func TestSocketLifecycle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	path := SocketPath(dir)
	stop := start(t, path, newFake())
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("dir: %v %v", fi, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("socket: %v %v", fi, err)
	}
	if err := Serve(context.Background(), path, newFake()); err == nil {
		t.Fatal("a second Serve on the same socket must fail")
	}
	if _, err := (&Client{SocketPath: path}).Health(); err != nil {
		t.Fatalf("first server damaged by the second: %v", err)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("socket file left behind: %v", err)
	}

	// A stale socket file (no listener) is replaced: leave one by killing a
	// listener without cleanup.
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	ln.(interface{ SetUnlinkOnClose(bool) }).SetUnlinkOnClose(false)
	ln.Close()
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("expected a stale socket file: %v", err)
	}
	stop2 := start(t, path, newFake())
	if _, err := (&Client{SocketPath: path}).Health(); err != nil {
		t.Fatalf("stale socket not replaced: %v", err)
	}
	_ = stop2()
}
