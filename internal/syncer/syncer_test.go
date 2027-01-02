package syncer

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/journal"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

type call struct {
	at  time.Time
	req engine.Request
}

// fakeEngine records calls, returns scripted results (then OK) and can block.
type fakeEngine struct {
	mu      sync.Mutex
	calls   []call
	script  []engine.Result
	errs    []error
	active  int
	maxAct  int
	block   chan struct{} // if non-nil, Sync waits for close or ctx
	entered chan struct{}
}

func (f *fakeEngine) Sync(ctx context.Context, req engine.Request) (engine.Result, error) {
	f.mu.Lock()
	f.calls = append(f.calls, call{time.Now(), req})
	i := len(f.calls) - 1
	f.active++
	if f.active > f.maxAct {
		f.maxAct = f.active
	}
	block, entered := f.block, f.entered
	var res engine.Result
	var err error
	if i < len(f.script) {
		res = f.script[i]
	}
	if i < len(f.errs) {
		err = f.errs[i]
	}
	f.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	f.mu.Lock()
	f.active--
	f.mu.Unlock()
	return res, err
}

func (f *fakeEngine) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeEngine) call(i int) call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[i]
}

type rig struct {
	s      *Syncer
	eng    *fakeEngine
	j      *journal.Journal
	ev     chan watcher.Event
	cancel context.CancelFunc
	done   chan error
}

func newRig(t *testing.T, cfg Config, eng *fakeEngine) *rig {
	r := newRigEng(t, cfg, eng)
	r.eng = eng
	return r
}

func newRigEng(t *testing.T, cfg Config, eng Engine) *rig {
	t.Helper()
	j, err := journal.Open(filepath.Join(t.TempDir(), "j.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { j.Close() })
	ev := make(chan watcher.Event, 64)
	s, err := New(cfg, eng, j, ev)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &rig{s: s, j: j, ev: ev, cancel: cancel, done: make(chan error, 1)}
	go func() { r.done <- s.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-r.done })
	return r
}

func (r *rig) send(path string) {
	r.ev <- watcher.Event{Op: watcher.OpWrite, Path: path, Time: time.Now()}
}

func waitFor(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	end := time.Now().Add(d)
	for !cond() {
		if time.Now().After(end) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func baseCfg() Config {
	return Config{
		Name:       "p",
		Request:    engine.Request{Local: "/x", Dest: "/y"},
		Debounce:   40 * time.Millisecond,
		MaxWait:    200 * time.Millisecond,
		BackoffMin: 40 * time.Millisecond,
		BackoffMax: time.Second,
		Linked:     true,
	}
}

func TestUnlinked(t *testing.T) {
	cfg := baseCfg()
	cfg.Linked = false
	cfg.PollInterval = 20 * time.Millisecond
	r := newRig(t, cfg, &fakeEngine{})
	r.send("a")
	r.send("b")
	r.s.SyncNow()
	waitFor(t, "journaled", 2*time.Second, func() bool { return r.j.PendingCount() == 2 })
	time.Sleep(200 * time.Millisecond)
	if n := r.eng.count(); n != 0 {
		t.Fatalf("engine called %d times while unlinked", n)
	}
	if st := r.s.Status(); st.State != StateUnlinked || st.Reason == "" {
		t.Fatalf("status %+v", st)
	}
}

func TestStartAndDebounce(t *testing.T) {
	// Wide margins: with short ones a stalled CI runner opened a gap in the
	// burst longer than the timers and the test saw an early sync.
	cfg := baseCfg()
	cfg.Debounce, cfg.MaxWait = 300*time.Millisecond, 2*time.Second
	r := newRig(t, cfg, &fakeEngine{})
	waitFor(t, "start sync", 2*time.Second, func() bool { return r.eng.count() == 1 })
	time.Sleep(100 * time.Millisecond)

	var lastEv time.Time
	for i := 0; i < 5; i++ {
		r.send(fmt.Sprint("f", i))
		lastEv = time.Now()
		time.Sleep(10 * time.Millisecond)
	}
	waitFor(t, "debounced sync", 2*time.Second, func() bool { return r.eng.count() == 2 })
	if got := r.eng.call(1).at.Sub(lastEv); got < 250*time.Millisecond {
		t.Fatalf("sync %v after last event, want about Debounce", got)
	}
	time.Sleep(500 * time.Millisecond)
	if n := r.eng.count(); n != 2 {
		t.Fatalf("burst produced %d syncs, want 1 extra", n)
	}

	// Continuous events beyond MaxWait force a sync before they stop.
	stop := time.Now().Add(5 * time.Second)
	for time.Now().Before(stop) && r.eng.count() < 3 {
		r.send("c")
		time.Sleep(10 * time.Millisecond)
	}
	if r.eng.count() < 3 {
		t.Fatal("no sync forced by MaxWait while events continued")
	}
}

func TestSingleFlightMarkAck(t *testing.T) {
	eng := &fakeEngine{block: make(chan struct{}), entered: make(chan struct{}, 4)}
	r := newRig(t, baseCfg(), eng)
	<-eng.entered
	// Entries written before the sync's Mark are covered by it; here the
	// start sync's mark is 0, so everything below is "during" the call.
	r.send("a")
	r.send("b")
	r.s.SyncNow()
	waitFor(t, "journaled", 2*time.Second, func() bool { return r.j.PendingCount() == 2 })
	time.Sleep(100 * time.Millisecond)
	if n := eng.count(); n != 1 {
		t.Fatalf("%d calls while blocked", n)
	}
	// Call 2 will block on a fresh gate; then release call 1.
	gate2 := make(chan struct{})
	eng.mu.Lock()
	old := eng.block
	eng.block = gate2
	eng.mu.Unlock()
	close(old)
	waitFor(t, "follow-up", 2*time.Second, func() bool { return eng.count() == 2 })
	// Call 1 succeeded with mark 0: entries appended during it stay pending.
	if n := r.j.PendingCount(); n != 2 {
		t.Fatalf("pending %d after first sync, want 2", n)
	}
	close(gate2)
	// The follow-up's mark covers both entries.
	waitFor(t, "ack", 2*time.Second, func() bool { return r.j.PendingCount() == 0 })
	time.Sleep(200 * time.Millisecond)
	if n := eng.count(); n != 2 {
		t.Fatalf("%d calls, want exactly one follow-up", n)
	}
	eng.mu.Lock()
	maxAct := eng.maxAct
	eng.mu.Unlock()
	if maxAct != 1 {
		t.Fatalf("%d concurrent engine calls", maxAct)
	}
}

func TestBlockedOutcomes(t *testing.T) {
	cases := []struct {
		name string
		res  engine.Result
		err  error
	}{
		{"DeleteGuard", engine.Result{Outcome: engine.DeleteGuard, Message: "m"}, nil},
		{"AccessCheckFailed", engine.Result{Outcome: engine.AccessCheckFailed}, nil},
		{"NeedsRelink", engine.Result{Outcome: engine.NeedsRelink}, nil},
		{"NeedsRepair", engine.Result{Outcome: engine.NeedsRepair}, nil},
		{"InnerMount", engine.Result{}, &engine.InnerMountError{Mounts: []string{"m"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := baseCfg()
			cfg.PollInterval = 30 * time.Millisecond
			eng := &fakeEngine{script: []engine.Result{c.res, c.res}, errs: []error{c.err, c.err}}
			r := newRig(t, cfg, eng)
			r.send("a") // journaled before or after the start sync
			waitFor(t, "blocked", 2*time.Second, func() bool { return r.s.Status().State == StateBlocked })
			base := eng.count()
			r.send("b")
			// Both stay: nothing is acknowledged. The journal writes to disk,
			// which can take long on a CI machine.
			waitFor(t, "both changes in the journal", 10*time.Second, func() bool { return r.j.PendingCount() == 2 })
			time.Sleep(250 * time.Millisecond)
			if n := eng.count(); n != base {
				t.Fatalf("engine called again: %d -> %d", base, n)
			}
			r.s.SyncNow()
			waitFor(t, "SyncNow call", 2*time.Second, func() bool { return eng.count() == base+1 })
			time.Sleep(100 * time.Millisecond)
			if n := eng.count(); n != base+1 {
				t.Fatalf("SyncNow triggered %d calls", n-base)
			}
		})
	}
}

func TestConfirmDeletesAndAuth(t *testing.T) {
	cfg := baseCfg()
	cfg.PollInterval = 30 * time.Millisecond
	eng := &fakeEngine{script: []engine.Result{
		{Outcome: engine.DeleteGuard}, {}, {}, {Outcome: engine.AuthRequired},
	}}
	r := newRig(t, cfg, eng)
	waitFor(t, "blocked", 2*time.Second, func() bool { return r.s.Status().State == StateBlocked })
	r.s.ConfirmDeletes()
	r.s.SyncNow()
	waitFor(t, "forced run", 2*time.Second, func() bool { return eng.count() >= 2 })
	r.s.SyncNow()
	waitFor(t, "third run", 2*time.Second, func() bool { return eng.count() >= 3 })
	if eng.call(0).req.ForceDeletes || !eng.call(1).req.ForceDeletes || eng.call(2).req.ForceDeletes {
		t.Fatal("ForceDeletes must be true only on the run right after ConfirmDeletes")
	}
	r.s.SyncNow()
	waitFor(t, "auth", 2*time.Second, func() bool { return r.s.Status().State == StateAuthRequired })
	n := eng.count()
	r.send("x")
	time.Sleep(250 * time.Millisecond)
	if eng.count() != n {
		t.Fatal("automatic retry while auth-required")
	}
	r.s.SyncNow()
	waitFor(t, "SyncNow retry", 2*time.Second, func() bool { return eng.count() == n+1 })
}

func TestPauseClearsConfirm(t *testing.T) {
	cfg := baseCfg()
	cfg.PollInterval = 30 * time.Millisecond
	eng := &fakeEngine{script: []engine.Result{{Outcome: engine.DeleteGuard}, {}, {}}}
	r := newRig(t, cfg, eng)
	waitFor(t, "blocked", 2*time.Second, func() bool { return r.s.Status().State == StateBlocked })
	r.s.ConfirmDeletes()
	r.s.Pause()
	r.s.Resume()
	r.s.SyncNow()
	waitFor(t, "run after resume", 2*time.Second, func() bool { return eng.count() >= 2 })
	if eng.call(1).req.ForceDeletes {
		t.Fatal("a confirmation survived Pause")
	}
}

func TestBackoff(t *testing.T) {
	eng := &fakeEngine{script: []engine.Result{
		{Outcome: engine.Retryable}, {Outcome: engine.Retryable}, {Outcome: engine.OK},
		{Outcome: engine.Offline},
	}}
	cfg := baseCfg()
	cfg.BackoffMin = 60 * time.Millisecond
	r := newRig(t, cfg, eng)
	waitFor(t, "recovered", 3*time.Second, func() bool {
		st := r.s.Status()
		return eng.count() == 3 && st.State == StateIdle
	})
	gap1 := eng.call(1).at.Sub(eng.call(0).at)
	gap2 := eng.call(2).at.Sub(eng.call(1).at)
	if gap1 < 50*time.Millisecond || gap2 < gap1*3/2 {
		t.Fatalf("gaps %v, %v: want second about twice the first", gap1, gap2)
	}
	if st := r.s.Status(); st.Failures != 0 || st.LastSync.IsZero() {
		t.Fatalf("status %+v", st)
	}
	r.s.SyncNow()
	waitFor(t, "offline", 2*time.Second, func() bool { return r.s.Status().State == StateOffline })
}

func TestShutdownDuringSync(t *testing.T) {
	eng := &fakeEngine{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	r := newRig(t, baseCfg(), eng)
	<-eng.entered
	before := runtime.NumGoroutine()
	_ = before
	r.cancel()
	select {
	case err := <-r.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	r.done <- nil // let the cleanup receive
	waitFor(t, "goroutines gone", 2*time.Second, func() bool { return runtime.NumGoroutine() <= before-2 })
}

func TestNeedsRepairRetriesThenBlocks(t *testing.T) {
	nr := engine.Result{Outcome: engine.NeedsRepair, Message: "must run --resync"}
	ok := engine.Result{Outcome: engine.OK}
	var repairs atomic.Int32
	cfg := baseCfg()
	cfg.Repair = func(context.Context) error { repairs.Add(1); return nil }
	// NR, OK (resets the counter), then NR x4: three repairs, the 4th NR blocks.
	eng := &fakeEngine{script: []engine.Result{nr, ok, nr, nr, nr, nr}}
	r := newRig(t, cfg, eng)

	waitFor(t, "repair then OK", 2*time.Second, func() bool {
		return eng.count() == 2 && r.s.Status().State == StateIdle
	})
	if n := repairs.Load(); n != 1 {
		t.Fatalf("repairs after first NeedsRepair: %d, want 1", n)
	}
	r.s.SyncNow()
	waitFor(t, "blocked", 5*time.Second, func() bool { return r.s.Status().State == StateBlocked })
	if n := repairs.Load(); n != 4 { // 1 + 3 after the reset
		t.Fatalf("repair called %d times, want 4 (counter must reset on OK)", n)
	}
	if n := eng.count(); n != 6 {
		t.Fatalf("engine called %d times, want 6", n)
	}
	if st := r.s.Status(); st.Reason == "" {
		t.Fatal("blocked without a reason")
	}
}

func TestPermanentEngineErrorBlocks(t *testing.T) {
	cfg := baseCfg()
	cfg.PollInterval = 20 * time.Millisecond
	// What the runner returns when the binary is missing.
	err := fmt.Errorf("%w: starting rclone: %w", engine.ErrCannotRun, exec.ErrNotFound)
	eng := &fakeEngine{errs: []error{err}}
	r := newRig(t, cfg, eng)
	waitFor(t, "blocked", 2*time.Second, func() bool { return r.s.Status().State == StateBlocked })
	r.send("a")
	time.Sleep(300 * time.Millisecond) // several backoff intervals (40 ms) and polls
	if n := eng.count(); n != 1 {
		t.Fatalf("engine called %d times after a permanent error, want 1", n)
	}
}

// Fatal (an unrecognised rclone failure) retries with backoff and shows the
// rclone text; it never blocks the pair (D-034).
func TestFatalGoesToBackoff(t *testing.T) {
	cfg := baseCfg()
	cfg.BackoffMin = 500 * time.Millisecond // long enough for a slow CI machine to see it
	eng := &fakeEngine{script: []engine.Result{{Outcome: engine.Fatal, Message: "rclone failed: odd"}}}
	r := newRig(t, cfg, eng)
	waitFor(t, "backoff", 2*time.Second, func() bool { return r.s.Status().State == StateBackoff })
	if st := r.s.Status(); st.Reason != "rclone failed: odd" {
		t.Fatalf("reason %q", st.Reason)
	}
	waitFor(t, "retry", 2*time.Second, func() bool { return eng.count() >= 2 })
}

// failingJournal wraps a real journal and fails Append and/or Ack.
type failingJournal struct {
	*journal.Journal
	appendErr, ackErr error
}

func (f *failingJournal) Append(e journal.Entry) (uint64, error) {
	if f.appendErr != nil {
		return 0, f.appendErr
	}
	return f.Journal.Append(e)
}

func (f *failingJournal) Ack(m uint64) error {
	if f.ackErr != nil {
		return f.ackErr
	}
	return f.Journal.Ack(m)
}

func newFailingRig(t *testing.T, fj *failingJournal, eng *fakeEngine) (*Syncer, chan watcher.Event) {
	t.Helper()
	ev := make(chan watcher.Event, 8)
	s, err := New(baseCfg(), eng, fj, ev)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	return s, ev
}

func openJournal(t *testing.T) *journal.Journal {
	t.Helper()
	j, err := journal.Open(filepath.Join(t.TempDir(), "j.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { j.Close() })
	return j
}

// A journal that cannot be written makes the status "error" for good, while
// syncing carries on.
func TestJournalAppendFailureIsSticky(t *testing.T) {
	fj := &failingJournal{Journal: openJournal(t), appendErr: fmt.Errorf("disk full")}
	eng := &fakeEngine{}
	s, ev := newFailingRig(t, fj, eng)
	waitFor(t, "first sync", 2*time.Second, func() bool { return eng.count() >= 1 })
	ev <- watcher.Event{Op: watcher.OpWrite, Path: "a", Time: time.Now()}
	waitFor(t, "error state", 2*time.Second, func() bool { return s.Status().State == StateError })
	if r := s.Status().Reason; r != "the change journal cannot be written: disk full; restart cloudferry"+restartWords() {
		t.Fatalf("reason %q", r)
	}
	s.SyncNow()
	waitFor(t, "sync continues", 2*time.Second, func() bool { return eng.count() >= 2 })
	time.Sleep(100 * time.Millisecond)
	if st := s.Status(); st.State != StateError {
		t.Fatalf("error state overwritten: %+v", st)
	}
}

// A failed Ack after an OK sync leaves the entries pending and only sets Reason.
func TestAckFailureKeepsEntriesPending(t *testing.T) {
	j := openJournal(t)
	if _, err := j.Append(journal.Entry{Time: time.Now(), Op: journal.Op(watcher.OpWrite), Path: "a"}); err != nil {
		t.Fatal(err)
	}
	fj := &failingJournal{Journal: j, ackErr: fmt.Errorf("no space")}
	eng := &fakeEngine{}
	s, _ := newFailingRig(t, fj, eng)
	waitFor(t, "ack failure shown", 2*time.Second, func() bool { return s.Status().Reason != "" })
	st := s.Status()
	if st.State != StateIdle || st.Reason != "journal ack failed: no space" || st.Pending != 1 || st.LastSync.IsZero() {
		t.Fatalf("%+v", st)
	}
}

func TestPauseResume(t *testing.T) {
	cfg := baseCfg()
	cfg.PollInterval = 30 * time.Millisecond
	r := newRig(t, cfg, &fakeEngine{})
	waitFor(t, "start sync", 2*time.Second, func() bool { return r.eng.count() == 1 })
	r.s.Pause()
	time.Sleep(60 * time.Millisecond) // let a running poll finish
	n := r.eng.count()
	for i := 0; i < 3; i++ {
		r.send(fmt.Sprint("f", i))
	}
	r.s.SyncNow() // an explicit request does not start a sync either
	time.Sleep(10 * cfg.PollInterval)
	if got := r.eng.count(); got != n {
		t.Fatalf("%d syncs started while paused", got-n)
	}
	waitFor(t, "journaled", 2*time.Second, func() bool { return r.j.PendingCount() == 3 })
	if st := r.s.Status(); st.State != StatePaused || !st.Paused {
		t.Fatalf("status while paused: %+v", st)
	}
	r.s.Resume()
	waitFor(t, "sync after resume", 2*time.Second, func() bool { return r.eng.count() > n })
	if st := r.s.Status(); st.State == StatePaused || st.Paused {
		t.Fatalf("still paused: %+v", st)
	}
}

func TestRunIdleWaitsForSyncAndBlocksNewOnes(t *testing.T) {
	eng := &fakeEngine{block: make(chan struct{}), entered: make(chan struct{}, 4)}
	r := newRig(t, baseCfg(), eng)
	<-eng.entered // the start-up sync is running and blocked

	inF, releaseF := make(chan struct{}), make(chan struct{})
	res := make(chan error, 1)
	go func() {
		res <- r.s.RunIdle(context.Background(), func() error { close(inF); <-releaseF; return nil })
	}()
	select {
	case <-inF:
		t.Fatal("f ran while a sync was running")
	case <-time.After(100 * time.Millisecond):
	}
	close(eng.block) // the sync ends (every later call returns at once)
	select {
	case <-inF:
	case <-time.After(5 * time.Second):
		t.Fatal("f never ran after the sync ended")
	}
	r.s.SyncNow() // user asks while f runs
	time.Sleep(200 * time.Millisecond)
	if n := eng.count(); n != 1 {
		t.Fatalf("a sync started while f ran: %d calls", n)
	}
	close(releaseF)
	if err := <-res; err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the sync after f", 5*time.Second, func() bool { return eng.count() == 2 })
	time.Sleep(200 * time.Millisecond)
	if n := eng.count(); n != 2 {
		t.Fatalf("calls = %d, want exactly 2 (one start-up sync, one after f)", n)
	}
}

// TestUnblockNeverForces: after a delete-guard stop, Unblock returns the pair
// to normal and drops a pending confirmation; the sync that follows is a
// normal one (ForceDeletes false, invariant I4). It does nothing otherwise.
func TestUnblockNeverForces(t *testing.T) {
	eng := &fakeEngine{script: []engine.Result{{Outcome: engine.DeleteGuard}, {}}}
	r := newRig(t, baseCfg(), eng)
	waitFor(t, "blocked", 2*time.Second, func() bool { return r.s.Status().State == StateBlocked })
	r.s.ConfirmDeletes() // a confirmation is pending
	if !r.s.Unblock() {
		t.Fatal("Unblock refused a guard-blocked pair")
	}
	if st := r.s.Status(); st.State == StateBlocked || len(st.WouldDelete) != 0 {
		t.Fatalf("still blocked: %+v", st)
	}
	if err := r.s.RunIdle(context.Background(), func() error { return nil }); err != nil { // asks for the sync, as the API does
		t.Fatal(err)
	}
	waitFor(t, "normal sync", 2*time.Second, func() bool { return eng.count() >= 2 })
	if eng.call(1).req.ForceDeletes {
		t.Fatal("the sync after Unblock was forced")
	}
	waitFor(t, "idle", 2*time.Second, func() bool { return r.s.Status().State == StateIdle })
	if r.s.Unblock() {
		t.Fatal("Unblock on a healthy pair must do nothing")
	}
}

// TestSyncHeld: a sync run inside the idle section goes through the syncer:
// not forced, reported to OnResult, journal acked, status updated; outside
// RunIdle it is refused.
func TestSyncHeld(t *testing.T) {
	eng := &fakeEngine{}
	results := make(chan engine.Outcome, 4)
	cfg := baseCfg()
	cfg.OnResult = func(r engine.Result, _ error) { results <- r.Outcome }
	r := newRig(t, cfg, eng)
	waitFor(t, "start-up sync", 2*time.Second, func() bool { return r.s.Status().State == StateIdle && eng.count() >= 1 })
	for len(results) > 0 {
		<-results
	}
	if _, err := r.s.SyncHeld(context.Background()); err == nil {
		t.Fatal("SyncHeld ran outside RunIdle")
	}
	if _, err := r.j.Append(journal.Entry{Time: time.Now(), Op: journal.OpWrite, Path: "a.txt"}); err != nil {
		t.Fatal(err)
	}
	n := eng.count()
	var res engine.Result
	err := r.s.RunIdle(context.Background(), func() (err error) {
		res, err = r.s.SyncHeld(context.Background())
		return err
	})
	if err != nil || res.Outcome != engine.OK {
		t.Fatalf("SyncHeld: %v %+v", err, res)
	}
	if eng.call(n).req.ForceDeletes {
		t.Fatal("SyncHeld was forced")
	}
	select {
	case <-results:
	default:
		t.Fatal("OnResult was not called")
	}
	if c := r.j.PendingCount(); c != 0 {
		t.Fatalf("journal not acked: %d pending", c)
	}
	if st := r.s.Status(); st.LastSync.IsZero() || st.Outcome != "OK" {
		t.Fatalf("status not updated: %+v", st)
	}
}
