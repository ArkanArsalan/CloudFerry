package testutil

import (
	"runtime"
	"testing"
)

func TestNeedsShell(t *testing.T) {
	var skipped, ran bool
	t.Run("sub", func(t *testing.T) {
		defer func() { skipped = t.Skipped() }()
		NeedsShell(t)
		ran = true
	})
	if windows := runtime.GOOS == "windows"; skipped != windows || ran == windows {
		t.Errorf("on %s: skipped %v, ran %v", runtime.GOOS, skipped, ran)
	}
}
