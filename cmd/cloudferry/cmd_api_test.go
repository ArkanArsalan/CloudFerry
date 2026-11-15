package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/journal"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

type stubEngine struct {
	mu     sync.Mutex
	result engine.Result
	forced []bool
}

func (s *stubEngine) Sync(_ context.Context, req engine.Request) (engine.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forced = append(s.forced, req.ForceDeletes)
	return s.result, nil
}

func (s *stubEngine) calls() []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]bool(nil), s.forced...)
}

// stubDaemon runs a syncer whose engine always returns res.
func stubDaemon(t *testing.T, name string, res engine.Result) (*pairDaemon, *stubEngine) {
	t.Helper()
	j, err := journal.Open(filepath.Join(t.TempDir(), "j.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { j.Close() })
	eng := &stubEngine{result: res}
	s, err := syncer.New(syncer.Config{Name: name, Request: engine.Request{Local: "/x", Dest: "y"}, Linked: true,
		BackoffMin: time.Minute, Debounce: time.Hour}, eng, j, make(chan watcher.Event))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	return &pairDaemon{s: s}, eng
}

func waitCond(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !cond(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timeout waiting for %s", what)
		}
	}
}

func TestBackendConfirmDeletesOnlyWhenGuardBlocked(t *testing.T) {
	idle, _ := stubDaemon(t, "idle", engine.Result{Outcome: engine.OK})
	idle.pair.Name = "idle"
	guard, geng := stubDaemon(t, "guard", engine.Result{Outcome: engine.DeleteGuard})
	guard.pair.Name = "guard"
	other, oeng := stubDaemon(t, "other", engine.Result{Outcome: engine.AccessCheckFailed})
	other.pair.Name = "other"
	b := &daemonBackend{ds: []*pairDaemon{idle, guard, other}}
	waitCond(t, "states", func() bool {
		return idle.s.Status().State == syncer.StateIdle && guard.s.Status().State == syncer.StateBlocked && other.s.Status().State == syncer.StateBlocked
	})
	for _, name := range []string{"idle", "other"} {
		if err := b.ConfirmDeletes(name); !errors.Is(err, api.ErrConflict) {
			t.Errorf("%s: err = %v, want ErrConflict", name, err)
		}
	}
	if err := b.ConfirmDeletes("missing"); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	if n := len(oeng.calls()); n != 1 {
		t.Errorf("refused confirm still started a sync: %v", oeng.calls())
	}
	if err := b.ConfirmDeletes("guard"); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "forced sync", func() bool { return len(geng.calls()) == 2 })
	if c := geng.calls(); c[0] || !c[1] {
		t.Errorf("ForceDeletes per run = %v, want [false true]", c)
	}
}

// startDaemon runs the daemon in-process and waits for its socket.
func (e *testEnv) startDaemon(t *testing.T) (stop func() int, sock string) {
	t.Helper()
	sock = api.SocketPath(filepath.Join(e.root, "xr", "cloudferry"))
	ctx, cancel := context.WithCancel(context.Background())
	logs := &lockedBuf{}
	e.logs = logs
	done := make(chan int, 1)
	go func() { done <- runDaemon(ctx, []string{"--config", e.cfg}, logs, logs) }()
	cl := &api.Client{SocketPath: sock}
	waitCond(t, "the daemon's socket\n"+logs.String(), func() bool { _, err := cl.Health(); return err == nil })
	var once sync.Once
	code := -1
	return func() int {
		once.Do(func() {
			cancel()
			select {
			case code = <-done:
			case <-time.After(30 * time.Second):
				t.Error("daemon did not stop")
			}
		})
		return code
	}, sock
}

func TestCLIUsesDaemonSocket(t *testing.T) {
	e := newTestEnv(t)
	e.linked(t)
	stop, sock := e.startDaemon(t)
	defer stop()

	// status and sync answer from the API, not from the state files.
	if code, out, errs := e.cf("status"); code != 0 || !strings.Contains(out, "linked:      yes\n") || !strings.Contains(out, "daemon running (PID") {
		t.Fatalf("status: %d %q %q", code, out, errs)
	}
	if code, out, errs := e.cf("sync", "t"); code != 0 || !strings.Contains(out, "asked the running CloudFerry") {
		t.Fatalf("sync: %d %q %q", code, out, errs)
	}
	if code, _, errs := e.cf("sync", "--confirm-deletes", "t"); code != 1 || !strings.Contains(errs, "not blocked by the delete guard") {
		t.Errorf("confirm-deletes on a healthy pair: %d %q", code, errs)
	}

	if code, out, errs := e.cf("pause", "t"); code != 0 {
		t.Fatalf("pause: %d %q %q", code, out, errs)
	}
	if _, out, _ := e.cf("status"); !strings.Contains(out, "state:       paused") {
		t.Errorf("status after pause:\n%s", out)
	}
	if st, err := readState(e.statePath()); err != nil || !st.Paused {
		t.Errorf("paused is not persisted: %+v %v", st, err)
	}
	if code, _, errs := e.cf("sync", "t"); code != 1 || !strings.Contains(errs, "paused") {
		t.Errorf("sync of a paused pair: %d %q", code, errs)
	}
	if code, out, errs := e.cf("resume", "t"); code != 0 {
		t.Fatalf("resume: %d %q %q", code, out, errs)
	}
	if st, err := readState(e.statePath()); err != nil || st.Paused {
		t.Errorf("resume is not persisted: %+v %v", st, err)
	}
	if _, out, _ := e.cf("status"); strings.Contains(out, "state:       paused") {
		t.Errorf("status after resume:\n%s", out)
	}

	if code := stop(); code != 0 {
		t.Errorf("daemon exit %d", code)
	}
	if _, err := os.Lstat(sock); !os.IsNotExist(err) {
		t.Errorf("socket file left behind: %v", err)
	}
	if code, _, errs := e.cf("pause", "t"); code != 1 || !strings.Contains(errs, "cloudferry is not running; start it with `cloudferry run`") {
		t.Errorf("pause without daemon: %d %q", code, errs)
	}
}

func TestTrashEmptyRefusedWhileLocked(t *testing.T) {
	e := newTestEnv(t)
	trashed := filepath.Join(e.root, "xd", "cloudferry", "trash", "t", "20240101T000000Z-1", "a.txt")
	if err := os.MkdirAll(filepath.Dir(trashed), 0o755); err != nil {
		t.Fatal(err)
	}
	e.put(t, filepath.Dir(trashed), "a.txt", "x")
	lock, err := lockPair(filepath.Join(e.root, "xr", "cloudferry"), "t", "run")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	// flock is per open file description, so a second open in this process is refused too.
	var o, er strings.Builder
	code := run([]string{"trash", "empty", "--config", e.cfg, "--yes", "t"}, &o, &er)
	out, errs := o.String(), er.String()
	if code != 1 || !strings.Contains(errs, "stop cloudferry first") || strings.Contains(out, "Deleted") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errs)
	}
	if _, err := os.Stat(trashed); err != nil {
		t.Errorf("trash was touched: %v", err)
	}
}
