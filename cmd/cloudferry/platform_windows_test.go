//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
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

// Without the list of mounted drives every path counts as one: nothing that
// could be on one is entered or removed.
func TestWindowsMountLookupFailsClosed(t *testing.T) {
	old := mountTable
	t.Cleanup(func() { mountTable = old })
	mountTable = func() (map[string]bool, error) { return nil, errors.New("no volume list") }
	if !isMountPoint(`C:\Users\a\Documents`) {
		t.Error("a path passed although the list cannot be read")
	}
}

// Release unlocks by itself: a lock that only ends with the last handle would
// stay while anything else holds one.
func TestWindowsPairLockReleaseUnlocks(t *testing.T) {
	dir := t.TempDir()
	l, err := lockPair(dir, "p", "run")
	if err != nil {
		t.Fatal(err)
	}
	self := windows.CurrentProcess()
	var second windows.Handle
	if err := windows.DuplicateHandle(self, windows.Handle(l.f.Fd()), self, &second, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(second)
	if _, err := lockPair(dir, "p", "sync"); err == nil {
		t.Fatal("locked twice")
	}
	l.Release()
	again, err := lockPair(dir, "p", "sync")
	if err != nil {
		t.Fatal(err)
	}
	again.Release()
}

// A read-only copy that another program holds stays as it is, and read-only.
func TestWindowsInstallCopyOfAHeldFile(t *testing.T) {
	dir, final, rec := openedCopy(t, "old")
	part := final + ".part"
	putFile(t, part, "new", 0o600)
	f, err := os.Open(final) // does not let the file be replaced
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := (&daemonBackend{}).installCopy(part, dir, final, rec); err == nil {
		t.Error("replaced a file that another program holds")
	}
	if got := readFile(t, final); got != "old" {
		t.Errorf("copy holds %q", got)
	}
	if fi, err := os.Stat(final); err != nil || fi.Mode().Perm()&0o200 != 0 {
		t.Errorf("the copy became writable: %v %v", fi.Mode(), err)
	}
}
