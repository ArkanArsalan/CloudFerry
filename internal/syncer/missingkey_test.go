package syncer

import (
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// Issue #4, spec test 3 (syncer part): KeyMissing needs the user to sign in
// again. It is the auth-required state with the outcome's reason, and it does
// not retry with backoff (unlike KeyUnavailable).
func TestKeyMissingIsAuthRequiredWithoutBackoff(t *testing.T) {
	const msg = "its key was removed from your keyring. Sign in again to continue."
	eng := &fakeEngine{script: []engine.Result{{Outcome: engine.KeyMissing, Message: msg}}}
	r := newRig(t, baseCfg(), eng)
	waitFor(t, "auth-required", 2*time.Second, func() bool { return r.s.Status().State == StateAuthRequired })
	st := r.s.Status()
	if st.Outcome != "KeyMissing" || !strings.Contains(st.Reason, msg) || !st.LastSync.IsZero() {
		t.Fatalf("status %+v", st)
	}
	time.Sleep(400 * time.Millisecond) // several BackoffMin periods
	eng.mu.Lock()
	n := len(eng.calls)
	eng.mu.Unlock()
	if n != 1 || r.s.Status().State != StateAuthRequired {
		t.Fatalf("%d sync calls, state %v: want one call and still auth-required", n, r.s.Status().State)
	}
}
