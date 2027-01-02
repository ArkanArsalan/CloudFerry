package syncer

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/journal"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

// panicEngine panics on its first panicN calls, then returns OK.
type panicEngine struct {
	fakeEngine
	panicN int
	n      atomic.Int32
}

func (p *panicEngine) Sync(ctx context.Context, req engine.Request) (engine.Result, error) {
	if int(p.n.Add(1)) <= p.panicN {
		panic("boom")
	}
	return p.fakeEngine.Sync(ctx, req)
}

// A panic in the engine is a failed run (backoff), is reported, and the next
// run works.
func TestEnginePanicIsAFailedRun(t *testing.T) {
	var panics atomic.Int32
	cfg := baseCfg()
	cfg.OnPanic = func(where string, v any, stack []byte) {
		if where == "engine" && len(stack) > 0 {
			panics.Add(1)
		}
	}
	eng := &panicEngine{panicN: 1}
	r := newRigEng(t, cfg, eng)
	waitFor(t, "backoff after the panic", 2*time.Second, func() bool { return r.s.Status().State == StateBackoff })
	if st := r.s.Status(); st.Outcome != "error" || st.Failures != 1 {
		t.Fatalf("status = %+v", st)
	}
	waitFor(t, "retry succeeds", 3*time.Second, func() bool { return eng.fakeEngine.count() >= 1 })
	if panics.Load() != 1 {
		t.Fatalf("OnPanic called %d times", panics.Load())
	}
}

// A panic in the state machine stops that syncer only and shows an error;
// Run still returns on cancel.
func TestRunPanicShowsError(t *testing.T) {
	cfg := baseCfg()
	var once sync.Once
	var reported atomic.Bool
	cfg.OnPanic = func(string, any, []byte) { reported.Store(true) }
	cfg.OnChange = func(st Status) {
		if st.State == StateSyncing {
			once.Do(func() { panic("state machine bug") })
		}
	}
	r := newRig(t, cfg, &fakeEngine{})
	waitFor(t, "error state", 2*time.Second, func() bool { return r.s.Status().State == StateError })
	if st := r.s.Status(); st.Reason == "" || !reported.Load() {
		t.Fatalf("status = %+v, reported = %v", st, reported.Load())
	}
	if want := "until CloudFerry is restarted" + restartWords() + "; please report it"; !strings.Contains(r.s.Status().Reason, want) {
		t.Errorf("%q, want %q", r.s.Status().Reason, want)
	}
	r.cancel()
	select {
	case err := <-r.done:
		r.done <- err // the cleanup waits for it too
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

// Three pairs, one whose engine always panics: the other two keep syncing.
func TestPanicInOnePairLeavesOthers(t *testing.T) {
	bad := &panicEngine{panicN: 1 << 30}
	good1, good2 := &fakeEngine{}, &fakeEngine{}
	rb := newRigEng(t, baseCfg(), bad)
	r1 := newRig(t, baseCfg(), good1)
	r2 := newRig(t, baseCfg(), good2)
	waitFor(t, "bad pair in error/backoff", 2*time.Second, func() bool { return rb.s.Status().State == StateBackoff })
	r1.send("a.txt")
	r2.send("b.txt")
	waitFor(t, "good pairs sync again", 3*time.Second, func() bool { return good1.count() >= 2 && good2.count() >= 2 })
	for _, r := range []*rig{r1, r2} {
		if st := r.s.Status().State; st == StateError || st == StateBackoff {
			t.Fatalf("healthy pair in state %s", st)
		}
	}
}

// The engine goroutine never blocks handing back its result, so it cannot leak
// when the Run loop crashed and nobody reads done: the result waits in the
// buffer. (Run is not started here, so nobody reads done.)
func TestEngineResultDoesNotBlockWithoutReader(t *testing.T) {
	j, err := journal.Open(filepath.Join(t.TempDir(), "j.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	s, err := New(baseCfg(), &fakeEngine{}, j, make(chan watcher.Event))
	if err != nil {
		t.Fatal(err)
	}
	s.startSync(context.Background(), true)
	waitFor(t, "result buffered", 2*time.Second, func() bool { return len(s.done) == 1 })
}
