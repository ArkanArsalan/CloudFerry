//go:build !windows

package testutil

import (
	"os"
	"path/filepath"
	"testing"
)

// Unreadable makes the file or folder at path one that cannot be read, until
// the returned function or the end of the test. It does not stop root.
func Unreadable(t testing.TB, path string) (restore func()) {
	t.Helper()
	return chmod(t, path, 0)
}

// Unwritable makes the file dir/name one that cannot be replaced, until the
// returned function or the end of the test. It does not stop root.
func Unwritable(t testing.TB, dir, name string) (restore func()) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	return chmod(t, dir, 0o500)
}

func chmod(t testing.TB, path string, mode os.FileMode) func() {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	restore := func() { _ = os.Chmod(path, fi.Mode().Perm()) }
	t.Cleanup(restore)
	return restore
}
