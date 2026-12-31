package syncer

import (
	"context"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// A pair that syncs as a whole stops like a delete-guard stop: no retries,
// nothing to confirm, what the run did is kept, "Sync now" tries again.
func TestDuplicateNamesBlocksAWholePair(t *testing.T) {
	eng := &fakeEngine{script: []engine.Result{{Outcome: engine.DuplicateNames, Message: "two items",
		Conflicts: []string{"c.txt"}, Skipped: []string{"s"}}}}
	cfg := baseCfg()
	cfg.PollInterval = 20 * time.Millisecond
	r := newRig(t, cfg, eng)
	waitFor(t, "blocked", time.Second, func() bool { return r.s.Status().State == StateBlocked })
	r.send("a.txt")
	// The journal writes to disk, which can take long on a CI machine.
	waitFor(t, "the change in the journal", 10*time.Second, func() bool { return r.s.Status().Pending == 1 })
	r.s.ConfirmDeletes()
	time.Sleep(150 * time.Millisecond)
	st := r.s.Status()
	if eng.count() != 1 || st.Reason != "two items" || !st.NextRetry.IsZero() || st.Failures != 0 || st.GuardStopped() ||
		st.Outcome != "DuplicateNames" || len(st.Conflicts) != 1 || len(st.Skipped) != 1 || st.Pending != 1 {
		t.Fatalf("calls %d, %+v", eng.count(), st)
	}
	r.s.SyncNow()
	waitFor(t, "idle", time.Second, func() bool { return r.s.Status().State == StateIdle })
	if eng.call(1).req.ForceDeletes || !eng.call(1).req.UserStarted {
		t.Fatalf("retry request %+v", eng.call(1).req)
	}
}

// After a restart the stop is still there: no start-up run, only a user's.
func TestDuplicateStopSurvivesARestart(t *testing.T) {
	eng := &fakeEngine{}
	cfg := baseCfg()
	cfg.PollInterval = 20 * time.Millisecond
	cfg.DuplicateStop = "two items"
	r := newRig(t, cfg, eng)
	r.send("a.txt")
	time.Sleep(150 * time.Millisecond)
	if st := r.s.Status(); eng.count() != 0 || st.State != StateBlocked || st.Reason != "two items" || st.Outcome != "DuplicateNames" || st.GuardStopped() {
		t.Fatalf("calls %d, %+v", eng.count(), st)
	}
	r.s.SyncNow()
	waitFor(t, "idle", time.Second, func() bool { return r.s.Status().State == StateIdle })
}

// The sync run before a folder change keeps what it reported too, without
// acknowledging anything or changing the state.
func TestSyncHeldKeepsWhatADuplicateRunReported(t *testing.T) {
	eng := &fakeEngine{script: []engine.Result{{}, {Outcome: engine.DuplicateNames, Message: "two items",
		Conflicts: []string{"c.txt"}, Skipped: []string{"s"}}}}
	r := newRig(t, baseCfg(), eng)
	waitFor(t, "start-up sync", 2*time.Second, func() bool { return r.s.Status().State == StateIdle && eng.count() == 1 })
	before := r.s.Status()
	r.send("a.txt")
	waitFor(t, "the change", time.Second, func() bool { return r.s.Status().Pending == 1 })
	var st Status
	if err := r.s.RunIdle(context.Background(), func() error {
		_, err := r.s.SyncHeld(context.Background())
		st = r.s.Status()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(st.Conflicts) != 1 || len(st.Skipped) != 1 || st.Pending != 1 || !st.LastSync.Equal(before.LastSync) || st.State == StateBlocked {
		t.Fatalf("%+v", st)
	}
}
