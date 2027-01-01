//go:build windows

package main

import (
	"path/filepath"

	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	// Also registers the Windows platform with platform.Current().
	"github.com/ArkanArsalan/CloudFerry/internal/platform/windows"
)

func init() {
	units.HomeRefuse = windows.HomeRefuse
	shortcutFolders = windows.Shortcuts
	mayRun = func() error {
		exe, err := executablePath()
		if err != nil {
			return err
		}
		return refuseCutOff(filepath.Dir(exe))
	}
}
