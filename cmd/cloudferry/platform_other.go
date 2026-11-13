//go:build !linux

package main

import (
	"errors"

	"github.com/bezon/cloudferry/internal/config"
)

// platformEnv: only Linux is supported in v0.1 (D-019).
func platformEnv() (config.Env, func(string) ([]string, error), error) {
	return config.Env{}, nil, errors.New("not supported on this OS yet (v0.1 supports Linux only)")
}

// fsType is not available on this OS.
var fsType = func(string) (string, error) { return "", errors.New("not supported") }
