//go:build windows

package main

import (
	"path/filepath"
	"testing"
)

func TestWindowsPlatformIsRegistered(t *testing.T) {
	d := t.TempDir()
	for _, v := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(v, d)
	}
	env, inner, err := platformEnv()
	if err != nil {
		t.Fatal(err)
	}
	if env.Dirs.Config != filepath.Join(d, "cloudferry") || inner == nil {
		t.Errorf("got %+v", env.Dirs)
	}
	if err := env.CheckSyncDir(`\\server\share\docs`); err == nil {
		t.Error("a network share passed")
	}
}

func TestWindowsMountLookupIgnoresCapitals(t *testing.T) {
	old := mountTable
	t.Cleanup(func() { mountTable = old })
	mountTable = func() (map[string]bool, error) { return map[string]bool{`C:\Mnt\Usb`: true}, nil }
	if !isMountPoint(`c:\mnt\usb\`) {
		t.Error("another spelling of a mounted folder is not one")
	}
	if isMountPoint(`c:\mnt`) {
		t.Error("its parent is one")
	}
}
