package syncer

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

var recheckStop = engine.Result{Outcome: engine.DuplicateNames, Message: "two items", Recheck: true}

// A stop that either side can put right is looked at again by the poll, and the
// same stop is reported once.
func TestRecheckedStopIsPolled(t *testing.T) {
	eng := &fakeEngine{script: []engine.Result{recheckStop, recheckStop, recheckStop}}
	var mu sync.Mutex
	var said []string
	cfg := baseCfg()
	cfg.PollInterval = 20 * time.Millisecond
	cfg.OnEvent = func(kind string, data any) {
		if kind == "error" {
			mu.Lock()
			defer mu.Unlock()
			said = append(said, data.(string))
		}
	}
	r := newRig(t, cfg, eng)
	waitFor(t, "idle", time.Second, func() bool { return r.s.Status().State == StateIdle && eng.count() >= 4 })
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(said, []string{"two items"}) || eng.call(3).req.UserStarted || r.s.Status().Recheck {
		t.Fatalf("events %q, %+v", said, r.s.Status())
	}
}

// A change on this computer looks again too, and a stop that is back after a
// good run is reported again.
func TestRecheckedStopRunsAfterAChange(t *testing.T) {
	eng := &fakeEngine{script: []engine.Result{recheckStop, {}, recheckStop}}
	var mu sync.Mutex
	errs := 0
	cfg := baseCfg()
	cfg.OnEvent = func(kind string, _ any) {
		if kind == "error" {
			mu.Lock()
			defer mu.Unlock()
			errs++
		}
	}
	r := newRig(t, cfg, eng)
	waitFor(t, "the stop", time.Second, func() bool { return r.s.Status().State == StateBlocked })
	if st := r.s.Status(); !st.Recheck || st.Reason != "two items" || !st.NextRetry.IsZero() || st.Failures != 0 {
		t.Fatalf("%+v", st)
	}
	r.send("a.txt")
	waitFor(t, "idle", time.Second, func() bool { return r.s.Status().State == StateIdle && eng.count() == 2 })
	r.send("a.txt")
	waitFor(t, "stopped again", time.Second, func() bool { return r.s.Status().State == StateBlocked && eng.count() == 3 })
	mu.Lock()
	defer mu.Unlock()
	if errs != 2 || eng.call(1).req.UserStarted {
		t.Fatalf("%d error events", errs)
	}
}

// A change made while a stopped run was running starts the next run.
func TestRecheckedStopKeepsAChangeMadeDuringIt(t *testing.T) {
	eng := &fakeEngine{script: []engine.Result{recheckStop}, block: make(chan struct{}), entered: make(chan struct{}, 1)}
	r := newRig(t, baseCfg(), eng)
	<-eng.entered
	r.send("a.txt")
	waitFor(t, "the change", time.Second, func() bool { return r.s.Status().Pending == 1 })
	close(eng.block)
	waitFor(t, "idle", time.Second, func() bool { return eng.count() == 2 && r.s.Status().State == StateIdle })
}

// A stop that did not run keeps the list of the files that the last run
// skipped. A run of folders in which others ran replaces it.
func TestRecheckedStopKeepsTheSkippedFiles(t *testing.T) {
	partly := engine.Result{Outcome: engine.PartlyBlocked, Recheck: true}
	for _, c := range []struct {
		name string
		next engine.Result
		want []string
	}{{"a stop", recheckStop, []string{"a link"}}, {"other folders ran", partly, nil}} {
		eng := &fakeEngine{script: []engine.Result{{Skipped: []string{"a link"}}, c.next}}
		r := newRig(t, baseCfg(), eng)
		waitFor(t, "the first run", time.Second, func() bool { return eng.count() == 1 && r.s.Status().State == StateIdle })
		r.send("a.txt")
		waitFor(t, c.name, time.Second, func() bool {
			return eng.count() == 2 && r.s.Status().State != StateSyncing && r.s.Status().State != StatePending
		})
		if got := r.s.Status().Skipped; !slices.Equal(got, c.want) {
			t.Errorf("%s: skipped %q", c.name, got)
		}
	}
}
