//go:build linux

package main

import (
	"os"

	"github.com/bezon/cloudferry/internal/platform/linux"
)

func init() {
	newService = func() (serviceOps, error) { return linux.NewService(os.Getenv) }
}
