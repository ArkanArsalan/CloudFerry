package main

import (
	"os"
	"path/filepath"
)

// The installer puts rclone.exe, the tested version (D-063), next to this
// program. bundledRclone looks for the Linux layout, so that folder goes first
// in PATH and the default "rclone" means this one.
func init() {
	if exe, err := os.Executable(); err == nil {
		preferOwnRclone(filepath.Dir(exe))
	}
}

func preferOwnRclone(dir string) {
	fi, err := os.Stat(filepath.Join(dir, "rclone.exe"))
	if err != nil || !fi.Mode().IsRegular() {
		return
	}
	_ = os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}
