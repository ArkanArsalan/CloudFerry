package syncer

import (
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

func TestAuthRequiredReasonHasAuthHelp(t *testing.T) {
	cfg := baseCfg()
	cfg.AuthHelp = "Run \"cloudferry login p\" to sign in again."
	eng := &fakeEngine{script: []engine.Result{{Outcome: engine.AuthRequired, Message: "invalid session token"}}}
	r := newRig(t, cfg, eng)
	waitFor(t, "auth-required", 2*time.Second, func() bool { return r.s.Status().State == StateAuthRequired })
	if got := r.s.Status().Reason; !strings.Contains(got, cfg.AuthHelp) || !strings.Contains(got, "invalid session token") {
		t.Fatalf("Reason = %q", got)
	}
}

// A config whose key cannot be read keeps the pair in backoff with the unlock
// reason (it retries by itself); it is never "blocked" forever or a success.
func TestKeyUnavailableIsBackoffWithReason(t *testing.T) {
	eng := &fakeEngine{script: []engine.Result{{Outcome: engine.KeyUnavailable, Message: "unlock your keyring"}}}
	r := newRig(t, baseCfg(), eng)
	waitFor(t, "backoff", 2*time.Second, func() bool { return r.s.Status().State == StateBackoff })
	st := r.s.Status()
	if st.Reason != "unlock your keyring" || st.Outcome != "KeyUnavailable" || !st.LastSync.IsZero() {
		t.Fatalf("status %+v", st)
	}
}
