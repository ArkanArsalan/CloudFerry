//go:build windows

package main

import (
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	// Also registers the Windows platform with platform.Current().
	"github.com/ArkanArsalan/CloudFerry/internal/platform/windows"
)

func init() {
	units.HomeRefuse = windows.HomeRefuse
	shortcutFolders = windows.Shortcuts
}
