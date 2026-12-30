//go:build windows

package journal

import (
	"os"
	"testing"
)

// Windows has no umask.
func setUmask(int) int { return 0 }

// checkPerm checks what Windows can show of a mode: whether a file is
// read-only. Who may read it is decided by the folder's permissions.
func checkPerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm()&0o200 != want&0o200 {
		t.Errorf("%s has mode %o, want the write bit of %o", path, st.Mode().Perm(), want)
	}
}

// blockCompaction holds the journal as a virus scanner does, so that it cannot
// be replaced, until the returned function is called.
func blockCompaction(t *testing.T, path string) (unblock func()) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return func() { _ = f.Close() }
}

// compactSteps are the places inside a compaction on this system.
var compactSteps = []string{"written", "closed", "replaced"}
