//go:build !windows

package units

import "io/fs"

// hiddenOrSystem is false: this system has no such marks, only names that start
// with a dot. A variable so that tests on any system can mark files.
var hiddenOrSystem = func(fs.FileInfo) bool { return false }
