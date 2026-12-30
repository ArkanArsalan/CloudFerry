//go:build unix && !solaris && !illumos && !aix

package journal

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func setUmask(mask int) (old int) { return syscall.Umask(mask) }

func checkPerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != want {
		t.Errorf("%s has mode %o, want %o", path, st.Mode().Perm(), want)
	}
}

// blockCompaction makes compaction fail until the returned function is called.
func blockCompaction(t *testing.T, path string) (unblock func()) {
	t.Helper()
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	return func() { _ = os.Chmod(dir, 0o700) }
}

// compactSteps are the places inside a compaction on this system.
var compactSteps = []string{"written", "replaced"}
