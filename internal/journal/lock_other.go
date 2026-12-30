//go:build (!unix || solaris || illumos || aix) && !windows

package journal

import "os"

// lockFile is the fallback for systems without flock: it takes no lock, so
// single-writer protection is not enforced there.
func lockFile(f *os.File) error { return nil }
