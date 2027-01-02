package syncer

import (
	"runtime"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// The Linux texts do not change; Windows has no "cloudferry" on the PATH.
func TestLinkWordsOfWindowsAndLinux(t *testing.T) {
	unlinked := "not linked yet: run `cloudferry link`"
	relink := "rclone needs repair after an interrupted run and automatic repair is not available: " +
		"rclone's state could not be repaired automatically: the pair needs to be linked again (cloudferry link)"
	if runtime.GOOS == "windows" {
		unlinked = "not linked yet: set it up in the CloudFerry app"
		relink = "rclone needs repair after an interrupted run and automatic repair is not available: " +
			"rclone's state could not be repaired automatically: the pair needs to be linked again " +
			`(type in PowerShell: & "$env:LOCALAPPDATA\Programs\CloudFerry\cloudferry.exe" link p)`
	}
	cfg := baseCfg()
	cfg.Linked = false
	if got := newRig(t, cfg, &fakeEngine{}).s.Status().Reason; got != unlinked {
		t.Errorf("%q, want %q", got, unlinked)
	}
	r := newRig(t, baseCfg(), &fakeEngine{script: []engine.Result{{Outcome: engine.NeedsRepair}}})
	waitFor(t, "blocked", 2*time.Second, func() bool { return r.s.Status().State == StateBlocked })
	if got := r.s.Status().Reason; got != relink {
		t.Errorf("%q, want %q", got, relink)
	}
}

// restartWords follows "restart CloudFerry": on Windows opening the app again
// does not restart the daemon.
func restartWords() string {
	if runtime.GOOS == "windows" {
		return " (sign out of Windows and in again)"
	}
	return ""
}
