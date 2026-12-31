//go:build windows

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
// from the first link on, whatever Windows calls them in its language: nothing
// is written through them.
func TestWindowsShortcutsAreLeftOut(t *testing.T) {
	e := env(t)
	music := filepath.Join(e.home, "Music") // e.home is the profile
	put(t, music, "song.txt", "song")
	compatJunction(t, filepath.Join(e.local, "Eigene Musik"), music)
	put(t, e.local, "a.txt", "a")
	put(t, e.cloud, "eigene musik/phone.txt", "phone") // made on a phone, in other capitals
	e.link()
	put(t, e.cloud, "eigene musik/later.txt", "later")
	mustCF(t, e, "sync", "t")
	mustCF(t, e, "sync", "t")

	sameFiles(t, "the shortcut's target", files(t, music), map[string]string{"song.txt": "song"})
	sameFiles(t, "cloud", files(t, e.cloud), map[string]string{"a.txt": "a", "eigene musik/phone.txt": "phone", "eigene musik/later.txt": "later"})
	if out := mustCF(t, e, "status", "t"); !strings.Contains(out, "Eigene Musik") {
		t.Errorf("status does not name what is left out:\n%s", out)
	}
}

// A junction that appears in a pair linked without it stops the pair, and doing
// what the message says gets it left out.
func TestWindowsJunctionThatAppearsLaterStopsThePair(t *testing.T) {
	e := env(t)
	put(t, e.local, "a.txt", "a")
	e.link()
	music := filepath.Join(e.home, "Music")
	put(t, music, "song.txt", "song")
	compatJunction(t, filepath.Join(e.local, "My Music"), music)
	put(t, e.cloud, "My Music/phone.txt", "phone")
	untouched := func(cloud map[string]string) {
		t.Helper()
		sameFiles(t, "the shortcut's target", files(t, music), map[string]string{"song.txt": "song"})
		sameFiles(t, "cloud", files(t, e.cloud), cloud)
	}

	out, errs, code := e.cf("sync", "t")
	if code == 0 || !strings.Contains(out+errs, "did not leave out: give the pair a new name in the config file") {
		t.Errorf("sync: exit %d\nstdout: %s\nstderr: %s", code, out, errs)
	}
	untouched(map[string]string{"a.txt": "a", "My Music/phone.txt": "phone"})

	body, err := os.ReadFile(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	renamed := strings.Replace(string(body), `name = "t"`, `name = "t2"`, 1)
	if err := os.WriteFile(e.cfg, []byte(renamed), 0o600); err != nil {
		t.Fatal(err)
	}
	mustCF(t, e, "link", "--yes", "t2")
	put(t, e.local, "b.txt", "b")
	mustCF(t, e, "sync", "t2")
	untouched(map[string]string{"a.txt": "a", "b.txt": "b", "My Music/phone.txt": "phone"})
}

// homeFolders runs "cloudferry folders home <sub> ...", which takes --config
// after its words.
func homeFolders(t *testing.T, e *testEnv, sub string, args ...string) {
	t.Helper()
	cmd := exec.Command(binPath, append([]string{"folders", "home", sub, "--config", e.cfg}, args...)...)
	cmd.Env, cmd.Dir = e.environ, e.root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("folders home %s %v: %v\n%s", sub, args, err, out)
	}
}

// Home mode through the daemon: a home folder with a junction is switched on; a
// second junction stops it, and switching it off and on again, as the message
// says, gets both left out.
func TestWindowsHomeFolderWithShortcuts(t *testing.T) {
	e := env(t)
	body := fmt.Sprintf("[daemon]\nrclone_config = %q\n\n[[pair]]\nname = \"t\"\nhome_mode = true\nprovider = \"icloud\"\n"+
		"remote = \"testremote\"\nremote_path = \"C\"\ndebounce = \"1s\"\nmax_wait = \"5s\"\npoll_interval = \"30s\"\n", e.rc)
	if err := os.WriteFile(e.cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	music, pictures, stuff := filepath.Join(e.home, "Music"), filepath.Join(e.home, "Pictures"), filepath.Join(e.home, "Stuff")
	put(t, music, "song.txt", "song")
	put(t, pictures, "photo.txt", "photo")
	put(t, stuff, "a.txt", "a")
	compatJunction(t, filepath.Join(stuff, "Eigene Musik"), music)
	put(t, e.cloud, "Stuff/eigene musik/phone.txt", "phone")
	stop := e.startRun()
	defer stop()
	want := map[string]string{"a.txt": "a", "eigene musik/phone.txt": "phone"}
	untouched := func() {
		t.Helper()
		sameFiles(t, "Music", files(t, music), map[string]string{"song.txt": "song"})
		sameFiles(t, "Pictures", files(t, pictures), map[string]string{"photo.txt": "photo"})
		sameFiles(t, "cloud", files(t, filepath.Join(e.cloud, "Stuff")), want)
	}
	synced := func(name string) {
		t.Helper()
		put(t, stuff, name, name)
		want[name] = name
		mustCF(t, e, "sync", "t")
		waitFor(t, time.Minute, name+" in the cloud", func() bool { return hasContent(e.cloud, "Stuff/"+name, name) })
	}

	homeFolders(t, e, "on", "--yes", "t", "Stuff")
	synced("b.txt")
	untouched()

	compatJunction(t, filepath.Join(stuff, "Eigene Bilder"), pictures)
	put(t, e.cloud, "Stuff/Eigene Bilder/phone.txt", "phone")
	want["Eigene Bilder/phone.txt"] = "phone"
	mustCF(t, e, "sync", "t")
	var out string
	waitFor(t, time.Minute, "the folder to stop", func() bool {
		out, _, _ = e.cf("status", "t")
		return strings.Contains(out, "did not leave out: switch the folder off and on again")
	})
	t.Logf("status:\n%s", out)
	untouched()

	homeFolders(t, e, "off", "t", "Stuff")
	homeFolders(t, e, "on", "--yes", "t", "Stuff")
	synced("c.txt")
	untouched()
}
