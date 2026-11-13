package syncer

import (
	"strings"
	"testing"
	"time"

	"github.com/bezon/cloudferry/internal/engine"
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
