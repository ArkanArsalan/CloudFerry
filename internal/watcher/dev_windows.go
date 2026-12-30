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

// deviceOf returns the serial number of the volume that holds path. It opens
// path as it is found, following a link, so that a mounted folder answers for
// its own volume (the watcher never gets that far: Go does not report junctions
// and mounted folders as folders). A volume that cannot be told counts as
// another one, so that the folder is left out and listed as skipped.
func deviceOf(path string, _ os.FileInfo) (uint64, bool) {
	if len(filepath.VolumeName(path)) == 2 { // a drive letter: allow long paths
		path = `\\?\` + filepath.Clean(path)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return unknownVolume, true
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(name, 0, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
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
