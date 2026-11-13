//go:build linux

package main

import (
	"os"

	"github.com/bezon/cloudferry/internal/config"
	"github.com/bezon/cloudferry/internal/platform/linux"
)

// platformEnv is the Linux glue: directories, sync-folder check, mount scan.
func platformEnv() (config.Env, func(string) ([]string, error), error) {
	d, err := linux.Dirs(os.Getenv)
	if err != nil {
		return config.Env{}, nil, err
	}
	return config.Env{
		Dirs:         config.Dirs{Home: d.Home, Config: d.Config, State: d.State, Data: d.Data, Runtime: d.Runtime},
		Providers:    []string{"icloud"},
		CheckSyncDir: linux.CheckSyncDir,
	}, linux.InnerMounts, nil
}

// fsType is the filesystem type of the mount holding a path.
var fsType = linux.FSType
