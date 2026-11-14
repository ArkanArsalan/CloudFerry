package syncer

import (
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

func partly(o engine.Outcome) engine.Result {
	return engine.Result{Outcome: engine.PartlyBlocked, Message: "folder A needs you: why",
		Blocked: []engine.BlockedUnit{{Folder: "A", Outcome: o, Reason: "why"}}}
}

// A partly blocked run is not a blocked pair: the state reads "attention"
// with the folder's reason, and changes and the poll keep syncing (the
// engine skips the stopped folder). A later OK clears it.
func TestPartlyBlockedOthersKeepSyncing(t *testing.T) {
	cfg := baseCfg()
	cfg.PollInterval = 40 * time.Millisecond
	eng := &fakeEngine{script: []engine.Result{partly(engine.DeleteGuard), partly(engine.DeleteGuard), partly(engine.DeleteGuard)}}
	r := newRig(t, cfg, eng)
	waitFor(t, "attention", 2*time.Second, func() bool { return r.s.Status().State == StateAttention })
	if st := r.s.Status(); st.Reason != "folder A needs you: why" || len(st.Blocked) != 1 {
		t.Fatalf("status %+v", st)
	}
	r.send("b/x.txt")
	waitFor(t, "more runs while attention", 2*time.Second, func() bool { return eng.count() >= 3 })
	waitFor(t, "clears after OK", 2*time.Second, func() bool { return r.s.Status().State == StateIdle })
	if st := r.s.Status(); st.Reason != "" || len(st.Blocked) != 0 {
		t.Fatalf("not cleared: %+v", st)
	}
}

// I6: a partly blocked run acknowledges nothing; the next run that ends OK
// acks everything up to its own mark. And a stuck pending entry starts no run.
func TestPartlyBlockedKeepsJournalPendingAndDoesNotLoop(t *testing.T) {
	cfg := baseCfg() // no polling
	eng := &fakeEngine{script: []engine.Result{{}, partly(engine.DeleteGuard)}}
	r := newRig(t, cfg, eng)
	waitFor(t, "start sync", 2*time.Second, func() bool { return r.s.Status().State == StateIdle && eng.count() == 1 })
	r.send("A/gone.txt")
	waitFor(t, "partly run", 2*time.Second, func() bool { return eng.count() >= 2 && r.s.Status().State == StateAttention })
	if n := r.j.PendingCount(); n != 1 {
		t.Fatalf("entry of the blocked folder was acked: pending %d", n)
	}
	n := eng.count()
	time.Sleep(300 * time.Millisecond)
	if eng.count() != n {
		t.Fatalf("pending entry made the pair run again: %d runs", eng.count()-n)
	}
	r.s.SyncNow() // user retry; the fake now answers OK
	waitFor(t, "ok run", 2*time.Second, func() bool { return r.s.Status().State == StateIdle })
	if n := r.j.PendingCount(); n != 0 {
		t.Fatalf("pending %d after an OK run", n)
	}
}

// I4: a confirmation works only while a folder is stopped by the guard
// (not for a missing folder), forces exactly one user-started run, and
// automatic runs are never user-started or forced.
func TestPartlyBlockedConfirm(t *testing.T) {
	cfg := baseCfg()
	eng := &fakeEngine{script: []engine.Result{partly(engine.AccessCheckFailed), partly(engine.AccessCheckFailed)}}
	r := newRig(t, cfg, eng)
	waitFor(t, "attention", 2*time.Second, func() bool { return r.s.Status().State == StateAttention })
	r.s.ConfirmDeletes() // a missing folder is not a guard stop: ignored
	r.s.SyncNow()
	waitFor(t, "user run", 2*time.Second, func() bool { return eng.count() >= 2 })
	if eng.call(1).req.ForceDeletes || !eng.call(1).req.UserStarted {
		t.Fatalf("access failure run: %+v", eng.call(1).req)
	}

	eng2 := &fakeEngine{script: []engine.Result{partly(engine.DeleteGuard), partly(engine.DeleteGuard)}}
	r2 := newRig(t, cfg, eng2)
	waitFor(t, "attention", 2*time.Second, func() bool { return r2.s.Status().State == StateAttention })
	if !r2.s.Status().GuardStopped() {
		t.Fatal("GuardStopped false")
	}
	r2.s.ConfirmDeletes()
	r2.s.SyncNow()
	waitFor(t, "forced run", 2*time.Second, func() bool { return eng2.count() >= 2 })
	if c := eng2.call(0).req; c.ForceDeletes || c.UserStarted {
		t.Fatalf("start-up run: %+v", c)
	}
	if c := eng2.call(1).req; !c.ForceDeletes || !c.UserStarted {
		t.Fatalf("confirmed run: %+v", c)
	}
	r2.s.SyncNow() // the confirmation is used up
	waitFor(t, "third run", 2*time.Second, func() bool { return eng2.count() >= 3 })
	if eng2.call(2).req.ForceDeletes {
		t.Fatal("force survived the confirmed run")
	}
}

// Unblock (folder switched off) forgets the list without forcing anything.
func TestPartlyBlockedUnblock(t *testing.T) {
	eng := &fakeEngine{script: []engine.Result{partly(engine.DeleteGuard)}}
	r := newRig(t, baseCfg(), eng)
	waitFor(t, "attention", 2*time.Second, func() bool { return r.s.Status().State == StateAttention })
	r.s.ConfirmDeletes()
	if !r.s.Unblock() {
		t.Fatal("Unblock refused")
	}
	if st := r.s.Status(); st.State != StateIdle || len(st.Blocked) != 0 {
		t.Fatalf("%+v", st)
	}
	r.s.SyncNow()
	waitFor(t, "run", 2*time.Second, func() bool { return eng.count() >= 2 })
	if eng.call(1).req.ForceDeletes {
		t.Fatal("forced after Unblock")
	}
}
