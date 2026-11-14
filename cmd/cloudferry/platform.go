package main

import (
	"github.com/ArkanArsalan/CloudFerry/internal/config"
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
	return config.Env{
		Dirs:         config.Dirs{Home: d.Home, Config: d.Config, State: d.State, Data: d.Data, Runtime: d.Runtime},
		Providers:    provider.Names(),
		CheckSyncDir: p.CheckSyncDir,
	}, p.InnerMounts, nil
}

// fsType is the filesystem type of the mount holding a path.
func fsType(path string) (string, error) { return platform.Current().FSType(path) }
