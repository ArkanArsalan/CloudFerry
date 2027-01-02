package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ArkanArsalan/CloudFerry/api"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"
)

type fakeBackend struct {
	hub   *Hub
	mu    sync.Mutex
	pairs map[string]*api.Pair
	syncs []string
}

func newFake() *fakeBackend {
	return &fakeBackend{hub: NewHub(), pairs: map[string]*api.Pair{"t": {Name: "t", State: "idle", Linked: true}}}
}

func (f *fakeBackend) Status() api.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return api.Status{Pairs: []api.Pair{*f.pairs["t"]}}
}
func (f *fakeBackend) Pair(n string) (api.Pair, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pairs[n]
	if !ok {
		return api.Pair{}, false
	}
	return *p, true
}
func (f *fakeBackend) SyncNow(n string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.pairs[n]; !ok {
		return fmt.Errorf("%w: no pair %q", api.ErrNotFound, n)
	}
	f.syncs = append(f.syncs, n)
	return nil
}
func (f *fakeBackend) SyncAll() { _ = f.SyncNow("t") }
func (f *fakeBackend) set(n string, paused bool) (api.Pair, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pairs[n]
	if !ok {
		return api.Pair{}, fmt.Errorf("%w: no pair %q", api.ErrNotFound, n)
	}
	p.Paused, p.State = paused, "idle"
	if paused {
		p.State = "paused"
	}
	return *p, nil
}
func (f *fakeBackend) Pause(n string) (api.Pair, error)  { return f.set(n, true) }
func (f *fakeBackend) Resume(n string) (api.Pair, error) { return f.set(n, false) }
func (f *fakeBackend) History(api.HistoryFilter) ([]api.HistoryEntry, int64, error) {
	return nil, 0, nil
}
func (f *fakeBackend) Conflicts(string) ([]api.Conflict, error)                  { return nil, nil }
func (f *fakeBackend) ResolveConflict(context.Context, api.ResolveRequest) error { return nil }
func (f *fakeBackend) Config() api.Config                                        { return api.Config{} }
func (f *fakeBackend) Trash(string) ([]api.TrashItem, error)                     { return nil, nil }
func (f *fakeBackend) RestoreTrash(string, string, string) (string, error) {
	return "", api.ErrNotFound
}
func (f *fakeBackend) CloudList(_ context.Context, n, path string) (api.CloudListing, error) {
	f.mu.Lock()
	p, ok := f.pairs[n]
	f.mu.Unlock()
	switch {
	case !ok:
		return api.CloudListing{}, fmt.Errorf("%w: no pair %q", api.ErrNotFound, n)
	case p.SignedOut:
		return api.CloudListing{}, fmt.Errorf("%w: signed out of iCloud; sign in first", api.ErrConflict)
	case path == "missing":
		return api.CloudListing{}, fmt.Errorf("%w: no such folder", api.ErrNotFound)
	}
	l := api.CloudListing{Path: path, CloudFolder: "Fedora Link"}
	if path == "" {
		l.Entries = []api.CloudEntry{{Name: "Fedora Link", IsDir: true, Size: -1, Sync: "cloud_folder"}, {Name: "n.txt", Size: 3}}
	} else if path == "Fedora Link" {
		l.InsideCloudFolder = true
		l.Entries = []api.CloudEntry{{Name: "Docs", IsDir: true, Size: -1, Sync: "on"}, {Name: "Pics", IsDir: true, Size: -1, Sync: "off"}}
	}
	return l, nil
}
func (f *fakeBackend) Events() *Hub { return f.hub }
func (f *fakeBackend) ConfirmDeletes(n string) error {
	return fmt.Errorf("%w: not blocked", api.ErrConflict)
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
	c := &api.Client{SocketPath: api.SocketPath(t.TempDir())}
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
	if _, err := c.Pair("nope"); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("unknown pair: %v", err)
	}
	if err := c.Sync("nope"); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("sync unknown pair: %v", err)
	}
	if err := c.ConfirmDeletes("t"); !errors.Is(err, api.ErrConflict) {
		t.Errorf("confirm: %v", err)
	}
	var ae *api.APIError
	if err := c.Do("GET", "/v1/other", nil); !errors.As(err, &ae) || ae.Code != api.CodeNotFound || ae.HTTPStatus != 404 {
		t.Errorf("unknown path: %v", err)
	}
	if err := (&api.Client{SocketPath: filepath.Join(t.TempDir(), "x.sock")}).Sync("t"); !errors.Is(err, api.ErrNoDaemon) {
		t.Errorf("no daemon: %v", err)
	}

	// The key set of api.Pair is the one in docs/API.md.
	b, _ := json.Marshal(api.Pair{})
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	var got []string
	for k := range m {
		got = append(got, k)
	}
	want := []string{"name", "local", "remote", "provider", "linked", "paused", "state", "reason", "outcome",
		"last_sync", "last_attempt", "next_retry", "pending", "conflicts", "would_delete", "skipped", "unreadable", "web_url", "auth_help", "auth_age_days"}
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("api.Pair keys\n got %v\nwant %v", got, want)
	}
}

func TestSocketLifecycle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	path := api.SocketPath(dir)
	stop := start(t, path, newFake())
	// Windows has no mode bits: there the folder of the profile keeps others out.
	private := func(fi os.FileInfo, err error, perm os.FileMode) bool {
		return err == nil && (runtime.GOOS == "windows" || fi.Mode().Perm() == perm)
	}
	if fi, err := os.Stat(dir); !private(fi, err, 0o700) {
		t.Errorf("dir: %v %v", fi, err)
	}
	if fi, err := os.Stat(path); !private(fi, err, 0o600) {
		t.Errorf("socket: %v %v", fi, err)
	}
	if err := Serve(context.Background(), path, newFake()); err == nil {
		t.Fatal("a second Serve on the same socket must fail")
	}
	if _, err := (&api.Client{SocketPath: path}).Health(); err != nil {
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
	if _, err := (&api.Client{SocketPath: path}).Health(); err != nil {
		t.Fatalf("stale socket not replaced: %v", err)
	}
	_ = stop2()
}

func TestHub(t *testing.T) {
	h := NewHub()
	// A subscriber that never reads must not block Publish.
	_, stalled, cancel := h.Subscribe(-1)
	defer cancel()
	begin := time.Now()
	for i := 1; i <= 1100; i++ {
		h.Publish("t", "notice", map[string]int{"n": i})
	}
	if d := time.Since(begin); d > 2*time.Second {
		t.Fatalf("Publish blocked on a stalled subscriber: %v", d)
	}
	n := 0
	for range stalled { // dropped by the hub: closed after its buffer
		n++
	}
	if n != subBuffer {
		t.Errorf("stalled subscriber got %d events, want its buffer of %d", n, subBuffer)
	}

	replay, _, cancel2 := h.Subscribe(0)
	defer cancel2()
	if len(replay) != HubSize || replay[0].Seq != 101 || replay[HubSize-1].Seq != 1100 {
		t.Fatalf("buffer keeps the last %d: got %d events from %d", HubSize, len(replay), replay[0].Seq)
	}
	replay, _, cancel3 := h.Subscribe(1095)
	defer cancel3()
	if len(replay) != 5 || replay[0].Seq != 1096 {
		t.Errorf("since=1095 replayed %d events starting at %d, want 5 from 1096", len(replay), replay[0].Seq)
	}
	if r, _, c := h.Subscribe(-1); len(r) != 0 {
		t.Errorf("no since must not replay, got %d", len(r))
	} else {
		c()
	}
}

func TestEventsEndpoint(t *testing.T) {
	f := newFake()
	c := &api.Client{SocketPath: api.SocketPath(t.TempDir())}
	start(t, c.SocketPath, f)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ch, err := c.Events(ctx, -1)
	if err != nil {
		t.Fatal(err)
	}
	next := func() api.Event {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatal("stream closed")
			}
			return ev
		case <-ctx.Done():
			t.Fatal("timeout waiting for an event")
		}
		return api.Event{}
	}
	ev := next()
	var p api.Pair
	if ev.Kind != "state" || ev.Pair != "t" || json.Unmarshal(ev.Data, &p) != nil || p.State != "idle" {
		t.Fatalf("first event = %+v (pair %+v)", ev, p)
	}
	f.hub.Publish("t", "transfer", map[string]string{"op": "upload", "path": "a.txt"})
	ev = next()
	if ev.Kind != "transfer" || ev.Seq != 1 || ev.Pair != "t" || ev.Time.IsZero() || string(ev.Data) != `{"op":"upload","path":"a.txt"}` {
		t.Errorf("live event = %+v", ev)
	}
	var ae *api.APIError
	if _, err := c.Events(ctx, 0); err != nil { // since=0 is valid
		t.Fatal(err)
	}
	if err := c.Do("GET", "/v1/events?since=x", nil); !errors.As(err, &ae) || ae.Code != api.CodeBadRequest {
		t.Errorf("bad since: %v", err)
	}
	if err := c.Do("GET", "/v1/files/status?path=/x", nil); !errors.As(err, &ae) || ae.HTTPStatus != 501 || ae.Code != api.CodeUnavailable {
		t.Errorf("files/status: %v", err)
	}
}

func TestCloudListEndpoint(t *testing.T) {
	f := newFake()
	c := &api.Client{SocketPath: api.SocketPath(t.TempDir())}
	start(t, c.SocketPath, f)

	l, err := c.CloudList("t", "")
	if err != nil || len(l.Entries) != 2 || l.Entries[0].Sync != "cloud_folder" || l.CloudFolder != "Fedora Link" {
		t.Fatalf("root: %+v %v", l, err)
	}
	l, err = c.CloudList("t", "Fedora Link")
	if err != nil || !l.InsideCloudFolder || l.Entries[0].Sync != "on" || l.Entries[1].Sync != "off" {
		t.Fatalf("cloud folder: %+v %v", l, err)
	}
	if l, err = c.CloudList("t", "Other"); err != nil || l.Entries == nil {
		t.Fatalf("empty folder must give [] not null: %+v %v", l, err)
	}
	for _, bad := range []string{"../x", "a/../b", "/abs", "-r", "a//b", "./a", "a/.", "a\\b", "a\x00b", "a/"} {
		if _, err := c.CloudList("t", bad); !errors.Is(err, api.ErrBadRequest) {
			t.Errorf("path %q: %v, want bad request", bad, err)
		}
	}
	if _, err := c.CloudList("t", "missing"); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("missing folder: %v", err)
	}
	if _, err := c.CloudList("nope", ""); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("unknown pair: %v", err)
	}
	f.mu.Lock()
	f.pairs["t"].SignedOut = true
	f.mu.Unlock()
	if _, err := c.CloudList("t", ""); !errors.Is(err, api.ErrConflict) {
		t.Errorf("signed out: %v", err)
	}
}

func TestCheckCloudPath(t *testing.T) {
	for _, ok := range []string{"", "a", "a/b c/d", "Fedora Link/ü"} {
		if err := api.CheckCloudPath(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	long := make([]byte, api.CloudPathMax+1)
	for i := range long {
		long[i] = 'a'
	}
	if api.CheckCloudPath(string(long)) == nil {
		t.Error("too long accepted")
	}
}

func TestCloudListEndpointRawEncodedPaths(t *testing.T) {
	f := newFake()
	c := &api.Client{SocketPath: api.SocketPath(t.TempDir())}
	start(t, c.SocketPath, f)
	var ae *api.APIError
	for _, bad := range []string{"%2e%2e%2fx", "%2E%2E", "a%2F..%2Fb", "%2Fetc", "a%5Cb", "a%0Ab"} {
		if err := c.Do("GET", "/v1/pairs/t/cloud/list?path="+bad, nil); !errors.As(err, &ae) || ae.HTTPStatus != 400 {
			t.Errorf("path=%s: %v, want 400", bad, err)
		}
	}
	for _, ok := range []string{"Fedora%20Link", "Caf%C3%A9%20%E2%98%95%2Fr%C3%A9sum%C3%A9", "a+b", "Other"} {
		if err := c.Do("GET", "/v1/pairs/t/cloud/list?path="+ok, nil); err != nil && !errors.Is(err, api.ErrNotFound) {
			t.Errorf("path=%s: %v, want accepted", ok, err)
		}
	}
}
