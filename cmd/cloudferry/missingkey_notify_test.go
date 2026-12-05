package main

import (
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
)

// Issue #4, spec test 3 (notifier part): one "auth" notification for a
// KeyMissing result, none for the next identical result.
func TestKeyMissingNotifiesOnceAsAuth(t *testing.T) {
	r, f, _ := newRules()
	st := syncer.Status{State: syncer.StateAuthRequired, Outcome: engine.KeyMissing.String(), Reason: "sign in again"}
	r.onStatus("p", st)
	if f.count() != 1 {
		t.Fatalf("first result: %d notifications", f.count())
	}
	r.onStatus("p", st)
	if f.count() != 1 {
		t.Fatalf("repeated: %d notifications, want 1", f.count())
	}
}
