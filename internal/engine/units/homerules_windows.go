package units

import (
	"io/fs"
	"syscall"
)

// hiddenOrSystem reports whether Windows marks the entry as hidden or as part
// of the system. A variable so that tests on any system can mark files.
var hiddenOrSystem = func(fi fs.FileInfo) bool {
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	return ok && d.FileAttributes&(syscall.FILE_ATTRIBUTE_HIDDEN|syscall.FILE_ATTRIBUTE_SYSTEM) != 0
}
