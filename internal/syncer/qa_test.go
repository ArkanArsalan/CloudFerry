package syncer

import (
	"testing"
	"time"

	"github.com/bezon/cloudferry/internal/engine/rclonecmd"
)

// A ConfirmDeletes issued when the pair is not blocked by the delete guard
// (stale or misdirected confirmation) must not arm ForceDeletes for a later
// automatic run (PRD I4: deletions beyond the guard need explicit confirmation).
func TestQAStaleConfirmDoesNotForceAutomaticRun(t *testing.T) {
	eng := &fakeEngine{}
	r := newRig(t, baseCfg(), eng)
	waitFor(t, "start sync", 2*time.Second, func() bool { return eng.count() == 1 && r.s.Status().State == StateIdle })
	r.s.ConfirmDeletes() // state is idle, no DeleteGuard outstanding
	r.send("a")
	waitFor(t, "debounced run", 2*time.Second, func() bool { return eng.count() == 2 })
	if eng.call(1).req.ForceDeletes {
		t.Fatal("automatic run got ForceDeletes from a stale ConfirmDeletes")
	}
	_ = rclonecmd.OK
}
