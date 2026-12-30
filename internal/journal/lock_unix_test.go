//go:build unix && !solaris && !illumos && !aix

package journal

import (
	"errors"
	"os"
	"testing"
)

// Holding a handle on the pre-compaction inode must not let a second Open in.
func TestOldInodeHandleNoSecondOpen(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	defer j.Close()
	mustAppend(t, j, w("a"))
	old, err := os.OpenFile(p, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := j.Compact(); err != nil {
		t.Fatal(err)
	}
	if err := lockFile(old); err != nil { // lock on the orphan is free now
		t.Fatalf("orphan lock: %v", err)
	}
	for i := 0; i < 20; i++ {
		if j2, err := Open(p); err == nil {
			j2.Close()
			t.Fatal("second Open succeeded")
		} else if !errors.Is(err, ErrLocked) {
			t.Fatal(err)
		}
		if err := j.Compact(); err != nil {
			t.Fatal(err)
		}
	}
}
