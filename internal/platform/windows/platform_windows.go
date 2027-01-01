package windows

import (
	"os"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// Platform is the Windows implementation of platform.Platform.
type Platform struct{ platform.Unsupported }

var _ platform.Platform = Platform{}

func init() { platform.Register(Platform{}) }

func (Platform) Dirs() (platform.Dirs, error)              { return Dirs(os.Getenv) }
func (Platform) CheckSyncDir(path string) error            { return CheckSyncDir(path) }
func (Platform) InnerMounts(path string) ([]string, error) { return InnerMounts(path) }
func (Platform) MountPoints() (map[string]bool, error)     { return MountPoints() }
func (Platform) FSType(path string) (string, error)        { return FSType(path) }
func (Platform) Notifier() platform.Notifier               { return Notifier{} }
func (Platform) Secrets() platform.Secrets                 { return Credentials{} }

func (Platform) Service() (platform.ServiceManager, error) {
	s, err := NewService(os.Getenv)
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (Platform) FileManager() (platform.FileManager, error) {
	e, err := NewExplorer(os.Getenv)
	if err != nil {
		return nil, err
	}
	return e, nil
}
