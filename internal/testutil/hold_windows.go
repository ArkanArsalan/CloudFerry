package testutil

import (
	"path/filepath"
	"sync"
	"testing"

	"golang.org/x/sys/windows"
)

// Unreadable makes the file or folder at path one that cannot be read, until
// the returned function or the end of the test: it is held open, shared with
// nobody, as another program would hold it (Windows has no chmod).
func Unreadable(t testing.TB, path string) (restore func()) {
	t.Helper()
	return hold(t, path, 0)
}

// Unwritable makes the file dir/name one that cannot be replaced, until the
// returned function or the end of the test: it is held open, shared for reading
// only.
func Unwritable(t testing.TB, dir, name string) (restore func()) {
	t.Helper()
	return hold(t, filepath.Join(dir, name), windows.FILE_SHARE_READ)
}

func hold(t testing.TB, path string, share uint32) func() {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// Read access, because Windows enforces the share mode only of a handle
	// that asked for some. The backup flag is what opens a folder.
	h, err := windows.CreateFile(p, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	restore := sync.OnceFunc(func() { _ = windows.CloseHandle(h) })
	t.Cleanup(restore)
	return restore
}
