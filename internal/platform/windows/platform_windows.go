package windows

import (
	"os"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// Platform is the Windows implementation of platform.Platform. The parts it
// does not have yet (service, notifications, file manager, credential store)
// answer as unsupported.
type Platform struct{ platform.Unsupported }

var _ platform.Platform = Platform{}

func init() { platform.Register(Platform{}) }

func (Platform) Dirs() (platform.Dirs, error)              { return Dirs(os.Getenv) }
func (Platform) CheckSyncDir(path string) error            { return CheckSyncDir(path) }
func (Platform) InnerMounts(path string) ([]string, error) { return InnerMounts(path) }
func (Platform) MountPoints() (map[string]bool, error)     { return MountPoints() }
func (Platform) FSType(path string) (string, error)        { return FSType(path) }
