//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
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

// The home folder rules and the shortcuts of Windows come from the platform:
// without them nothing of the home folder would be refused.
func TestWindowsHomeRulesAreRegistered(t *testing.T) {
	if units.HomeRefuse == nil || shortcutFolders == nil {
		t.Fatal("not registered")
	}
	if why := units.HomeRefuse("AppData", filepath.Join(t.TempDir(), "AppData")); why == "" {
		t.Error("AppData is offered")
	}
	if got, err := shortcutFolders(t.TempDir()); err != nil || len(got) != 0 {
		t.Errorf("an empty folder: %v, %v", got, err)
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

// A copy that an editor holds cannot be replaced: it stays as it was, with its
// record, so that what the editor saves afterwards is not lost.
func TestWindowsInstallCopyOfAHeldFile(t *testing.T) {
	dir, final, rec := openedCopy(t, "old")
	if err := os.Chmod(final, 0o600); err != nil { // as CloudFerry leaves an opened copy
		t.Fatal(err)
	}
	editor, err := os.OpenFile(final, os.O_RDWR, 0) // does not let the file be replaced
	if err != nil {
		t.Fatal(err)
	}
	defer editor.Close()
	if err := installNew(t, dir, final, rec); err == nil {
		t.Error("replaced a file that another program holds")
	}
	if got, ok := readEdit(dir); !ok || got != rec {
		t.Errorf("record %+v %v, want %+v", got, ok, rec)
	}
	if !writable(t, final) || readFile(t, final) != "old" {
		t.Errorf("writable %v, content %q", writable(t, final), readFile(t, final))
	}
	if _, err := editor.WriteString("my edit"); err != nil {
		t.Fatal(err)
	}
	if err := editor.Close(); err != nil {
		t.Fatal(err)
	}
	if !(&daemonBackend{}).keepsCopy(dir, final) {
		t.Error("the edit counts as disposable")
	}
}

// An editor that saves and closes while the replace waits keeps what it saved.
func TestWindowsInstallCopyKeepsASaveMadeWhileItWaits(t *testing.T) {
	dir, final, rec := openedCopy(t, "old")
	if err := os.Chmod(final, 0o600); err != nil {
		t.Fatal(err)
	}
	editor, err := os.OpenFile(final, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer editor.Close()
	attempts := 0
	real := replaceCopy
	fakeReplace(t, func(from, to string, check func() error) error {
		return real(from, to, func() error {
			if attempts++; attempts == 3 { // the file was held twice
				if _, err := editor.WriteString("my edit"); err != nil {
					t.Error(err)
				}
				if err := editor.Close(); err != nil {
					t.Error(err)
				}
			}
			return check()
		})
	})
	if err := installNew(t, dir, final, rec); err != nil {
		t.Error(err)
	}
	if got := readFile(t, final); got != "my edit" || attempts != 3 {
		t.Errorf("content %q after %d attempts", got, attempts)
	}
	if !writable(t, final) || !(&daemonBackend{}).keepsCopy(dir, final) {
		t.Error("the edit counts as disposable")
	}
}
