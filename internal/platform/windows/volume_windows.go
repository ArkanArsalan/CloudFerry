package windows

type volumeFacts struct {
	driveType  uint32
	device     string
	fileSystem string
	busType    uint32
}

// CheckSyncDir returns nil if path may be used as a sync folder.
func CheckSyncDir(path string) error { return nil }

func checkSyncDir(path string, volume func(string) (volumeFacts, error)) error { return nil }

func judgeVolume(drive string, f volumeFacts) error { return nil }

// InnerMounts lists junctions and mounted folders inside path.
func InnerMounts(path string) ([]string, error) { return nil, nil }

// MountPoints is the set of mount points.
func MountPoints() (map[string]bool, error) { return nil, nil }

// FSType is the file system of the volume holding path.
func FSType(path string) (string, error) { return "", nil }

const (
	bus1394              = 4
	busUSB               = 7
	busSD                = 12
	busMMC               = 13
	busVirtual           = 14
	busFileBackedVirtual = 15
	busSpaces            = 16
)
