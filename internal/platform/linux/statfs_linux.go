package linux

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Filesystem magic numbers (include/uapi/linux/magic.h, statfs(2)).
var unsafeMagic = map[uint32]string{
	0x65735546: "fuse",
	0x6969:     "nfs",
	0xFF534D42: "cifs",
	0xFE534D42: "smb2",
	0x517B:     "smb",
	0x01021997: "9p",
	0x00C36400: "ceph",
	0x5346414F: "afs",
	0x564C:     "ncpfs",
	0x73757245: "coda",
}

// statfsName returns the name of an unsafe filesystem for f_type, or "".
func statfsName(fsType uint32) string { return unsafeMagic[fsType] }

// checkStatfs is a second, independent check next to the mount table: it asks
// the kernel for the filesystem type of path itself, so an incomplete
// mountinfo (for example in a sandbox) cannot hide a FUSE or network mount.
func checkStatfs(path string) error {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return fmt.Errorf("statfs %s: %w", path, err)
	}
	// Type is int64 or int32 depending on the architecture; compare as uint32.
	if name := statfsName(uint32(st.Type)); name != "" {
		return fmt.Errorf("%s is on a %s filesystem (statfs type 0x%x); sync folders must be on a local filesystem", path, name, uint32(st.Type))
	}
	return nil
}

// existingPart returns the nearest existing ancestor of p (p itself if it exists).
func existingPart(p string) string {
	for {
		if _, err := os.Lstat(p); err == nil {
			return p
		}
		parent := filepath.Dir(p)
		if parent == p {
			return p
		}
		p = parent
	}
}
