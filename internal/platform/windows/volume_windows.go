package windows

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// STORAGE_BUS_TYPE values (winioctl.h) that CheckSyncDir names.
const (
	busUnknown           = 0
	bus1394              = 4
	busUSB               = 7
	busISCSI             = 9
	busSD                = 12
	busMMC               = 13
	busVirtual           = 14
	busFileBackedVirtual = 15
	busSpaces            = 16
)

const (
	// CTL_CODE(IOCTL_STORAGE_BASE, 0x500, METHOD_BUFFERED, FILE_ANY_ACCESS).
	ioctlStorageQueryProperty = 0x002d1400
	// Where BusType stands in STORAGE_DEVICE_DESCRIPTOR.
	busTypeOffset = 28
	// IsReparseTagNameSurrogate (winnt.h): the entry stands for another one.
	nameSurrogate = 0x20000000
)

// volumeFacts is what decides whether a drive may hold a sync folder.
type volumeFacts struct {
	driveType  uint32 // GetDriveType
	device     string // what the drive letter stands for (QueryDosDevice)
	fileSystem string
	busType    uint32
}

// CheckSyncDir returns nil if path may be used as a sync folder: on a drive
// letter, not the drive itself, on a fixed local NTFS or ReFS drive, reached
// without a junction, link or mounted folder, and outside the folders that
// another cloud program manages. A path that does not exist yet is judged by the
// part that does. Anything that cannot be checked is an error (fail closed).
func CheckSyncDir(path string) error {
	return checkSyncDir(path, readVolume, func(p string) error { return checkCloudFolders(p, os.Environ()) })
}

func checkSyncDir(path string, volume func(drive string) (volumeFacts, error), managed func(path string) error) error {
	// Not filepath.Abs: GetFullPathName rewrites names, and a relative path has
	// no meaning for a sync folder.
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%q is not an absolute path", path)
	}
	p := filepath.Clean(path)
	drive := filepath.VolumeName(p)
	if len(drive) != 2 || drive[1] != ':' {
		return fmt.Errorf("%s is not on a drive letter; network shares and device paths cannot be synced", p)
	}
	if p == drive+`\` {
		return fmt.Errorf("%s is a whole drive; a sync folder cannot be a drive", p)
	}
	// The drive first: nothing on a network drive is opened.
	facts, err := volume(drive)
	if err != nil {
		return fmt.Errorf("cannot check the drive %s: %w", drive, err)
	}
	if err := judgeVolume(drive, facts); err != nil {
		return err
	}
	if err := checkPathPlain(drive, p); err != nil {
		return err
	}
	return managed(p)
}

// judgeVolume applies the drive rules to the facts of a drive.
func judgeVolume(drive string, f volumeFacts) error {
	refuse := func(what string) error {
		return fmt.Errorf("drive %s is %s; sync folders must be on a fixed local drive", drive, what)
	}
	switch f.driveType {
	case windows.DRIVE_FIXED:
	case windows.DRIVE_REMOTE:
		return refuse("a network drive")
	case windows.DRIVE_REMOVABLE:
		return refuse("a removable drive")
	case windows.DRIVE_CDROM:
		return refuse("a CD or DVD drive")
	case windows.DRIVE_RAMDISK:
		return refuse("a drive in memory")
	default:
		return refuse("of a kind that Windows cannot tell")
	}
	// SUBST gives a folder a second name, which the overlap rules would not see.
	if strings.HasPrefix(f.device, `\??\`) {
		return fmt.Errorf("drive %s is a substituted drive for %s; use the folder's real path", drive, strings.TrimPrefix(f.device, `\??\`))
	}
	switch f.busType {
	case busUnknown:
		return refuse("connected in a way that Windows cannot tell")
	case busISCSI:
		return refuse("a drive over the network")
	case busUSB:
		return refuse("an external USB drive")
	case bus1394:
		return refuse("an external drive")
	case busSD, busMMC:
		return refuse("a memory card")
	case busVirtual, busFileBackedVirtual:
		return refuse("a virtual drive")
	}
	if !strings.EqualFold(f.fileSystem, "NTFS") && !strings.EqualFold(f.fileSystem, "ReFS") {
		return fmt.Errorf("drive %s uses the %q file system; sync folders must be on NTFS or ReFS", drive, f.fileSystem)
	}
	return nil
}

// readVolume reads the facts of a drive letter such as "C:". It stops at the
// first fact that already refuses the drive, so that a network drive is not
// asked for more.
func readVolume(drive string) (volumeFacts, error) {
	var f volumeFacts
	name, err := windows.UTF16PtrFromString(drive)
	if err != nil {
		return f, err
	}
	root, err := windows.UTF16PtrFromString(drive + `\`)
	if err != nil {
		return f, err
	}
	if f.driveType = windows.GetDriveType(root); f.driveType != windows.DRIVE_FIXED {
		return f, nil
	}
	target := make([]uint16, windows.MAX_LONG_PATH)
	if _, err := windows.QueryDosDevice(name, &target[0], uint32(len(target))); err != nil {
		return f, fmt.Errorf("QueryDosDevice: %w", err)
	}
	if f.device = windows.UTF16ToString(target); strings.HasPrefix(f.device, `\??\`) {
		return f, nil
	}
	if f.busType, err = busType(drive); err != nil {
		return f, fmt.Errorf("cannot tell how the drive is connected: %w", err)
	}
	f.fileSystem, err = fileSystem(root)
	return f, err
}

func fileSystem(root *uint16) (string, error) {
	name := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumeInformation(root, nil, 0, nil, nil, nil, &name[0], uint32(len(name))); err != nil {
		return "", fmt.Errorf("GetVolumeInformation: %w", err)
	}
	return windows.UTF16ToString(name), nil
}

// busType asks the volume of a drive letter how its disk is connected. It
// opens the volume with no access rights, which needs no administrator.
func busType(drive string) (uint32, error) {
	name, err := windows.UTF16PtrFromString(`\\.\` + drive)
	if err != nil {
		return 0, err
	}
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h)
	query := [3]uint32{} // STORAGE_PROPERTY_QUERY: StorageDeviceProperty, PropertyStandardQuery
	out := make([]byte, 1024)
	var n uint32
	if err := windows.DeviceIoControl(h, ioctlStorageQueryProperty, (*byte)(unsafe.Pointer(&query)), uint32(unsafe.Sizeof(query)), &out[0], uint32(len(out)), &n, nil); err != nil {
		return 0, err
	}
	if n < busTypeOffset+4 {
		return 0, errors.New("the drive's description is too short")
	}
	return binary.LittleEndian.Uint32(out[busTypeOffset:]), nil
}

// checkPathPlain walks the existing part of p, a clean path on drive, from the
// top and refuses a junction, link or mounted folder anywhere in it.
func checkPathPlain(drive, p string) error {
	current, existing := drive+`\`, drive+`\`
	for _, name := range strings.Split(p[len(current):], `\`) {
		current = filepath.Join(current, name)
		surrogate, _, err := standsForAnother(current)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return fmt.Errorf("cannot check %s: %w", current, err)
		}
		if surrogate {
			return fmt.Errorf("%s is a junction, link or mounted folder; use the real path of the folder", current)
		}
		existing = current
	}
	// Second, independent check for a mounted folder.
	volume, err := volumePath(existing)
	if err != nil {
		return fmt.Errorf("cannot tell which drive holds %s: %w", existing, err)
	}
	if !strings.EqualFold(volume, drive+`\`) {
		return fmt.Errorf("%s is on another volume mounted at %s; sync folders cannot go through a mounted folder", p, volume)
	}
	return nil
}

func volumePath(path string) (string, error) {
	in, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	out := make([]uint16, windows.MAX_LONG_PATH)
	if err := windows.GetVolumePathName(in, &out[0], uint32(len(out))); err != nil {
		return "", err
	}
	return windows.UTF16ToString(out), nil
}

// fileAttributes reads the attributes of the entry at path, an absolute path on
// a drive letter, without following a link.
func fileAttributes(path string) (*uint16, uint32, error) {
	// The \\?\ form allows paths longer than MAX_PATH.
	name, err := windows.UTF16PtrFromString(`\\?\` + path)
	if err != nil {
		return nil, 0, err
	}
	attrs, err := windows.GetFileAttributes(name)
	return name, attrs, err
}

// standsForAnother reports whether the entry at path, an absolute path on a
// drive letter, is a name surrogate (junction, mounted folder or symbolic
// link), and whether it is a folder. It never follows one.
func standsForAnother(path string) (surrogate, dir bool, err error) {
	name, attrs, err := fileAttributes(path)
	if err != nil {
		return false, false, err
	}
	dir = attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		return false, dir, nil
	}
	// The reparse tag is in Reserved0 of the find data.
	var data windows.Win32finddata
	h, err := windows.FindFirstFile(name, &data)
	if err != nil {
		return false, dir, err
	}
	windows.FindClose(h)
	return data.Reserved0&nameSurrogate != 0, dir, nil
}

// InnerMounts lists the junctions and mounted folders strictly inside path,
// sorted. It does not enter them. Symbolic links are not listed, as on Linux:
// the sync skips them. A folder that cannot be read is an error (fail closed).
func InnerMounts(path string) ([]string, error) {
	root := filepath.Clean(path)
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // gone meanwhile: nothing inside
			}
			return err
		}
		if p == root {
			if !d.IsDir() {
				return fmt.Errorf("%s is not a folder", root)
			}
			return nil
		}
		// Go reports a junction and a mounted folder as irregular, not as a folder.
		if d.Type()&os.ModeIrregular == 0 || d.IsDir() {
			return nil
		}
		surrogate, dir, err := standsForAnother(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("cannot check %s: %w", p, err)
		}
		if surrogate && dir {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// MountPoints returns the drive letters and the folders that a volume is
// mounted at, from the system's volume list: no call touches the paths. A
// junction is not in that list. Failure to read it is an error (callers fail
// closed).
func MountPoints() (map[string]bool, error) {
	drives, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, fmt.Errorf("read the drive list: %w", err)
	}
	out := map[string]bool{}
	for i := range 26 {
		if drives&(1<<i) != 0 {
			out[string(rune('A'+i))+`:\`] = true
		}
	}
	volume := make([]uint16, windows.MAX_PATH+1)
	h, err := windows.FindFirstVolume(&volume[0], uint32(len(volume)))
	if err != nil {
		return nil, fmt.Errorf("read the volume list: %w", err)
	}
	defer windows.FindVolumeClose(h)
	for {
		points, err := volumeMountPoints(&volume[0])
		if err != nil {
			return nil, fmt.Errorf("read the mount points of a volume: %w", err)
		}
		for _, p := range points {
			out[filepath.Clean(p)] = true
		}
		err = windows.FindNextVolume(h, &volume[0], uint32(len(volume)))
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read the volume list: %w", err)
		}
	}
}

func volumeMountPoints(volume *uint16) ([]string, error) {
	need := uint32(windows.MAX_PATH + 1)
	for {
		buf := make([]uint16, need)
		err := windows.GetVolumePathNamesForVolumeName(volume, &buf[0], uint32(len(buf)), &need)
		if errors.Is(err, windows.ERROR_MORE_DATA) && need > uint32(len(buf)) {
			continue
		}
		if err != nil {
			return nil, err
		}
		// A list of NUL-terminated strings, ended by an empty one.
		var out []string
		for start, i := 0, 0; i < len(buf); i++ {
			if buf[i] != 0 {
				continue
			}
			if i == start {
				break
			}
			out = append(out, windows.UTF16ToString(buf[start:i]))
			start = i + 1
		}
		return out, nil
	}
}

// FSType is the file system of the volume that holds path, for example "NTFS".
// A path that does not exist yet is judged by its nearest existing ancestor.
func FSType(path string) (string, error) {
	existing, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) || filepath.Dir(existing) == existing {
			return "", err
		}
		existing = filepath.Dir(existing)
	}
	volume, err := volumePath(existing)
	if err != nil {
		return "", err
	}
	root, err := windows.UTF16PtrFromString(volume)
	if err != nil {
		return "", err
	}
	return fileSystem(root)
}
