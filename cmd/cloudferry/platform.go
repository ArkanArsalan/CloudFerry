package main

import (
	"errors"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

// platformEnv builds the config environment from the current platform and the
// provider registry, and returns the inner-mount scanner.
func platformEnv() (config.Env, func(string) ([]string, error), error) {
	p := platform.Current()
	d, err := p.Dirs()
	if err != nil {
		return config.Env{}, nil, err
	}
	ignores, suffixes := map[string][]string{}, map[string]string{}
	for _, name := range provider.Names() {
		pr, _ := provider.Get(name)
		ignores[name] = pr.ExtraIgnores()
		// iCloud and the generic provider keep the remote name they always had.
		if pr.AuthFlow() == provider.AuthBrowser {
			suffixes[name] = pr.BackendType()
		}
	}
	return config.Env{
		ProviderIgnores: ignores,
		RemoteSuffixes:  suffixes,
		// skip_gdocs, use_trash and the account are written by this sign-in.
		OwnSignIn:    map[string]string{"gdrive": "Google"},
		Dirs:         config.Dirs{Home: d.Home, Config: d.Config, State: d.State, Data: d.Data, Runtime: d.Runtime},
		Providers:    provider.Names(),
		CheckSyncDir: p.CheckSyncDir,
	}, p.InnerMounts, nil
}

// shortcutFolders names the folder shortcuts (engine.ShortcutNames) that lie
// directly in a folder and that a link of it leaves out; nil where the system
// has none. A variable so tests can inject them.
var shortcutFolders func(dir string) ([]string, error)

// fsType is the filesystem type of the mount holding a path.
func fsType(path string) (string, error) { return platform.Current().FSType(path) }

// mountTable is the set of mount points, read from the mount table only. A
// variable so tests can inject a table.
var mountTable = func() (map[string]bool, error) { return platform.Current().MountPoints() }

// mountLookup returns a function that says whether a path is a mount point.
// Where the platform has no mount table (ErrUnsupported) nothing is one; any
// other failure to read it fails closed: every path counts as a mount point.
func mountLookup() func(string) bool {
	m, err := mountTable()
	switch {
	case err == nil:
		points := make(map[string]bool, len(m))
		for p, is := range m {
			points[config.PathKey(p)] = is
		}
		return func(p string) bool { return points[config.PathKey(p)] }
	case errors.Is(err, platform.ErrUnsupported):
		return func(string) bool { return false }
	default:
		return func(string) bool { return true }
	}
}

// isMountPoint reports whether p is a mount point (see mountLookup). It never
// touches p.
func isMountPoint(p string) bool { return mountLookup()(p) }

func init() {
	// The home folder listing and the engine never touch a mounted drive.
	units.IsMount = isMountPoint
}
