package watcher

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// unknownVolume is no volume's serial number, which has 32 bits.
const unknownVolume = 1 << 32

// sameVolume compares two results of deviceOf. Two volumes that cannot be told
// are not known to be one.
func sameVolume(a, b uint64) bool { return a == b && a != unknownVolume }

// rootVolumeKnown reports whether deviceOf told the volume of the watched
// folder. A root that is gone has none either.
func rootVolumeKnown(dev uint64, ok bool) bool { return ok && dev != unknownVolume }

// longPath is path in the form that Windows accepts beyond 260 characters.
func longPath(path string) string {
	if len(filepath.VolumeName(path)) != 2 { // not a drive letter
		return path
	}
	return `\\?\` + filepath.Clean(path)
}

// openPath opens a file or folder, following a link, without keeping anyone
// from reading, writing, renaming or deleting it.
func openPath(path string, access, flags uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return windows.InvalidHandle, err
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	return windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|flags, 0)
}

// deviceOf returns the serial number of the volume that holds path. It opens
// path as it is found, following a link, so that a mounted folder answers for
// its own volume (the watcher never gets that far: Go does not report junctions
// and mounted folders as folders). A volume that cannot be told counts as
// another one, so that the folder is left out and listed as skipped.
func deviceOf(path string, _ os.FileInfo) (uint64, bool) {
	h, err := openPath(path, 0, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false // gone: there is nothing to enter
	}
	if err != nil {
		return unknownVolume, true
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return unknownVolume, true
	}
	return uint64(info.VolumeSerialNumber), true
}
