//go:build windows

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// compatJunction makes the kind of junction Windows puts in Documents for old
// programs ("My Music"): hidden, system, and nobody may list it.
func compatJunction(t *testing.T, link, target string) {
	t.Helper()
	run := func(name string, args ...string) {
		t.Helper()
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v: %s", name, args, err, out)
		}
	}
	run("cmd", "/c", "mklink", "/J", link, target)
	t.Cleanup(func() { os.Remove(link) })
	p, err := windows.UTF16PtrFromString(link)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM); err != nil {
		t.Fatal(err)
	}
	run("icacls", link, "/deny", "*S-1-1-0:(RD)", "/L")
	t.Cleanup(func() { _ = exec.Command("icacls", link, "/remove:d", "*S-1-1-0", "/L").Run() })
}

// The program leaves the shortcuts of a Documents folder out on both sides,
// from the first link on: nothing is written through them.
func TestWindowsShortcutsAreLeftOut(t *testing.T) {
	e := env(t)
	music := filepath.Join(e.root, "Music")
	put(t, music, "song.txt", "song")
	compatJunction(t, filepath.Join(e.local, "My Music"), music)
	put(t, e.local, "a.txt", "a")
	put(t, e.cloud, "my music/phone.txt", "phone") // made on a phone, in other capitals
	e.link()
	put(t, e.cloud, "my music/later.txt", "later")
	mustCF(t, e, "sync", "t")
	mustCF(t, e, "sync", "t")

	sameFiles(t, "the shortcut's target", files(t, music), map[string]string{"song.txt": "song"})
	sameFiles(t, "cloud", files(t, e.cloud), map[string]string{"a.txt": "a", "my music/phone.txt": "phone", "my music/later.txt": "later"})
	if out := mustCF(t, e, "status", "t"); !strings.Contains(out, "My Music") {
		t.Errorf("status does not name what is left out:\n%s", out)
	}
}

// A junction that appears in a pair linked without it stops the pair.
func TestWindowsJunctionThatAppearsLaterStopsThePair(t *testing.T) {
	e := env(t)
	put(t, e.local, "a.txt", "a")
	e.link()
	music := filepath.Join(e.root, "Music")
	put(t, music, "song.txt", "song")
	compatJunction(t, filepath.Join(e.local, "My Music"), music)
	put(t, e.cloud, "My Music/phone.txt", "phone")

	out, errs, code := e.cf("sync", "t")
	if code == 0 || !strings.Contains(out+errs, "mount point lies inside") {
		t.Errorf("sync: exit %d\nstdout: %s\nstderr: %s", code, out, errs)
	}
	sameFiles(t, "the shortcut's target", files(t, music), map[string]string{"song.txt": "song"})
	sameFiles(t, "cloud", files(t, e.cloud), map[string]string{"a.txt": "a", "My Music/phone.txt": "phone"})
}
