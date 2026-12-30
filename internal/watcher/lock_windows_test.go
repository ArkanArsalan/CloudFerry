package watcher

import (
	"os/exec"
	"testing"
)

// lockFolder makes path a folder that cannot be listed ("read data / list
// directory").
func lockFolder(t *testing.T, path string) {
	t.Helper()
	denyFolder(t, path, "(RD)")
}

// denyFolder denies a right on path to everyone (S-1-1-0), which also holds for
// an administrator, until the test ends.
func denyFolder(t *testing.T, path, right string) {
	t.Helper()
	icacls := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("icacls", append([]string{path}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("icacls: %v: %s", err, out)
		}
	}
	icacls("/deny", "*S-1-1-0:"+right)
	t.Cleanup(func() { icacls("/remove:d", "*S-1-1-0") })
}
