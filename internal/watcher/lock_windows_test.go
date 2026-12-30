package watcher

import (
	"os/exec"
	"testing"
)

// lockFolder makes path a folder that cannot be listed: everyone (S-1-1-0) is
// denied "read data / list directory", which also holds for an administrator.
func lockFolder(t *testing.T, path string) {
	t.Helper()
	icacls := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("icacls", append([]string{path}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("icacls: %v: %s", err, out)
		}
	}
	icacls("/deny", "*S-1-1-0:(RD)")
	t.Cleanup(func() { icacls("/remove:d", "*S-1-1-0") })
}
