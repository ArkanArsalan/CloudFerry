//go:build unix

package watcher

import (
	"os"
	"testing"
)

// lockFolder makes path a folder that cannot be listed.
func lockFolder(t *testing.T, path string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("needs a non-root unix user")
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o755) })
}
