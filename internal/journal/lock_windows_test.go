//go:build windows

package journal

import (
	"errors"
	"os"
	"testing"
)

func refusesSecondWriter(t *testing.T, path, when string) {
	t.Helper()
	j, err := Open(path)
	if !errors.Is(err, ErrLocked) {
		if err == nil {
			j.Close()
		}
		t.Fatalf("second writer %s: %v", when, err)
	}
}

// A replace that fails, because another program holds the journal, leaves the
// old journal in use and locked.
func TestWindowsCompactionOfAHeldJournal(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	defer j.Close()
	mustAppend(t, j, w("a"))
	unblock := blockCompaction(t, p)
	defer unblock()
	if err := j.Compact(); err == nil {
		t.Fatal("replaced a journal that another program holds")
	}
	refusesSecondWriter(t, p, "after a failed replace")
	mustAppend(t, j, w("b"))
	if _, err := os.Stat(p + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("tmp left behind: %v", err)
	}
	unblock()
	if err := j.Compact(); err != nil {
		t.Fatal(err)
	}
	refusesSecondWriter(t, p, "after a compaction")
	j.Close()
	j = openT(t, p)
	defer j.Close()
	if j.PendingCount() != 2 {
		t.Fatalf("pending %d", j.PendingCount())
	}
}

// If the journal cannot be opened again it says that it is broken, and writes
// no more; what was recorded is all there for the next one.
func TestWindowsCompactionThatCannotReopen(t *testing.T) {
	old := reopen
	t.Cleanup(func() { reopen = old })
	gone := errors.New("cannot open")
	reopen = func(string) (*os.File, error) { return nil, gone }
	p := newPath(t)
	j := openT(t, p)
	defer j.Close()
	mustAppend(t, j, w("a"))
	mustAppend(t, j, w("b"))
	if err := j.Compact(); !errors.Is(err, gone) {
		t.Fatalf("Compact: %v", err)
	}
	if _, err := j.Append(w("c")); !errors.Is(err, gone) {
		t.Fatalf("Append on a broken journal: %v", err)
	}
	if err := j.Ack(1); !errors.Is(err, gone) {
		t.Fatalf("Ack on a broken journal: %v", err)
	}
	refusesSecondWriter(t, p, "while the broken journal is open")
	j.Close()
	reopen = old
	j = openT(t, p)
	defer j.Close()
	if j.Damaged() || j.PendingCount() != 2 {
		t.Fatalf("damaged=%v pending=%d", j.Damaged(), j.PendingCount())
	}
}

// A journal that is gone must not come back empty.
func TestWindowsReopenCreatesNothing(t *testing.T) {
	p := newPath(t)
	if f, err := reopen(p); err == nil {
		f.Close()
		t.Fatal("opened a journal that is not there")
	}
}
