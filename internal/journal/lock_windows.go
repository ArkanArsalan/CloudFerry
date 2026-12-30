package journal

import (
	"errors"
	"fmt"
	"os"

	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
)

// openLocked takes the lock of the journal at path and opens the journal.
// A file that is open cannot be replaced on Windows, so the lock is not on the
// journal but on <path>.lock, which is never replaced or removed: it stays with
// this holder while compaction closes and replaces the journal.
func openLocked(path string) (*os.File, func(), error) {
	l, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, nil, fmt.Errorf("journal: %w", err)
	}
	if testHookBeforeLock != nil {
		testHookBeforeLock()
	}
	if err := lockFile(l); err != nil {
		l.Close()
		if errors.Is(err, ErrLocked) {
			return nil, nil, fmt.Errorf("%w: %s", ErrLocked, path)
		}
		return nil, nil, fmt.Errorf("journal: lock %s: %w", path, err)
	}
	unlock := func() {
		_ = fsutil.Unlock(l)
		_ = l.Close()
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		unlock()
		return nil, nil, fmt.Errorf("journal: %w", err)
	}
	return f, unlock, nil
}

// lockFile takes an exclusive, non-blocking lock on f.
func lockFile(f *os.File) error {
	ok, err := fsutil.TryLock(f, true)
	if err == nil && !ok {
		return ErrLocked
	}
	return err
}

// lockNew does nothing: the lock is on a file of its own.
func lockNew(*os.File) error { return nil }

// reopen opens the journal again. It never creates one: a journal that is gone
// must not come back empty. A variable so that tests can make it fail.
var reopen = func(path string) (f *os.File, err error) {
	err = fsutil.WhileHeld(func() error {
		f, err = os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o600)
		return err
	})
	return f, err
}

// swap gives nf, which is the file tmp, the journal's place. Both files are
// closed for the rename. On an error the journal is the old one and usable, or
// it is reported as failed and nothing more is written.
func (j *Journal) swap(nf *os.File, tmp string) error {
	if err := nf.Close(); err != nil {
		return err
	}
	if err := j.f.Close(); err != nil {
		return j.fail(err)
	}
	compactStep("closed")
	replaced := fsutil.Replace(tmp, j.path)
	compactStep("replaced")
	f, err := reopen(j.path)
	if err != nil {
		return j.fail(errors.Join(replaced, err))
	}
	j.f = f
	if replaced != nil {
		return replaced
	}
	// A folder cannot be flushed here; flushing the new file is the nearest.
	if err := f.Sync(); err != nil {
		return j.fail(err)
	}
	return nil
}

// truncate cuts the journal that is open as f, to drop a torn tail. It goes by
// the path: a handle opened for appending may not cut a file on Windows.
func truncate(f *os.File, size int64) error { return os.Truncate(f.Name(), size) }
