//go:build !windows

package journal

import (
	"errors"
	"fmt"
	"os"

	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
)

const openAttempts = 10

// openLocked opens path, takes the lock and verifies that the locked file is
// still the file at path. A compaction renames a new file over the journal and
// then closes the old one, which releases its lock; an Open that had opened the
// old inode could otherwise lock it afterwards and write to an orphan. Nothing
// touches the file before this check passes. The lock is on the journal file
// itself, so closing it releases it and unlock has nothing to do.
func openLocked(path string) (*os.File, func(), error) {
	for range openAttempts {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			return nil, nil, fmt.Errorf("journal: %w", err)
		}
		if testHookBeforeLock != nil {
			testHookBeforeLock()
		}
		if err := lockFile(f); err != nil {
			f.Close()
			if errors.Is(err, ErrLocked) {
				return nil, nil, fmt.Errorf("%w: %s", ErrLocked, path)
			}
			return nil, nil, fmt.Errorf("journal: lock %s: %w", path, err)
		}
		fi, err1 := f.Stat()
		pi, err2 := os.Stat(path)
		if err1 == nil && err2 == nil && os.SameFile(fi, pi) {
			return f, func() {}, nil
		}
		f.Close()
	}
	return nil, nil, fmt.Errorf("journal: %s was replaced repeatedly while opening", path)
}

// lockNew locks the file a compaction writes, before it gets the journal's
// name, so that the lock is never absent.
func lockNew(f *os.File) error { return lockFile(f) }

// swap gives nf, which is the file tmp, the journal's place. On an error the
// journal stays as it was.
func (j *Journal) swap(nf *os.File, tmp string) error {
	if err := fsutil.Replace(tmp, j.path); err != nil {
		return err
	}
	compactStep("replaced")
	old := j.f
	j.f = nf
	old.Close()
	return nil
}

// truncate cuts the journal that is open as f, to drop a torn tail.
func truncate(f *os.File, size int64) error { return f.Truncate(size) }
