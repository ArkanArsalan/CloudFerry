package rclonecmd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	winplatform "github.com/ArkanArsalan/CloudFerry/internal/platform/windows"
)

const hiddenSystem = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM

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
	p, err := windows.UTF16PtrFromString(link)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetFileAttributes(p, hiddenSystem); err != nil {
		t.Fatal(err)
	}
	run("icacls", link, "/deny", "*S-1-1-0:(RD)", "/L")
	t.Cleanup(func() { _ = exec.Command("icacls", link, "/remove:d", "*S-1-1-0", "/L").Run() })
	if _, err := os.ReadDir(link); err == nil {
		t.Fatalf("%s can still be listed: the deny rule is not in place", link)
	}
}

// listTree lists what is under root, links not followed, with the content of files.
func listTree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			rel += "/"
		} else if d.Type().IsRegular() && filepath.Base(p) != MarkerName {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel += "=" + string(b)
		}
		out = append(out, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func junctionStillThere(t *testing.T, link string) {
	t.Helper()
	p, _ := windows.UTF16PtrFromString(link)
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		t.Errorf("the junction is gone: %v", err)
		return
	}
	if attrs&hiddenSystem != hiddenSystem || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		t.Errorf("the junction changed: attributes %#x", attrs)
	}
}

// throughJunctions gives the runner the checks the program has on Windows:
// they, not lines of the test, keep the target of a junction safe.
func throughJunctions(e *realEnv) {
	e.runner.InnerMounts = winplatform.InnerMounts
	e.runner.Shortcuts = func(dir string) ([]string, error) { return winplatform.HiddenLinks(dir, engine.ShortcutNames()) }
}

// musicJunction puts the shortcut "My Music" into the local folder, with a song
// in its target, and returns a check that neither was touched.
func musicJunction(t *testing.T, e *realEnv) (music string, untouched func(step string)) {
	t.Helper()
	music = filepath.Join(filepath.Dir(e.local), "Music")
	if err := os.Mkdir(music, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(music, "song.txt"), []byte("song"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(e.local, "My Music")
	compatJunction(t, link, music)
	return music, func(step string) {
		t.Helper()
		if got := listTree(t, music); !slices.Equal(got, []string{"song.txt=song"}) {
			t.Errorf("%s: the target of the junction changed: %v", step, got)
		}
		junctionStillThere(t, link)
	}
}

// ofTheName lists what the cloud holds under the junction's name, in any
// spelling.
func ofTheName(t *testing.T, e *realEnv) []string {
	t.Helper()
	return slices.DeleteFunc(listTree(t, e.remote), func(p string) bool {
		return !strings.HasPrefix(strings.ToLower(p), "my music")
	})
}

// TestWindowsBisyncAndCompatibilityJunctions records what the real rclone does
// with such a junction. Without a rule it writes a cloud folder of that name
// through the junction and deletes the cloud file in the next run, so
// InnerMounts must not leave junctions out on their attributes alone. With the
// product's own checks the link leaves the name out, in any spelling.
func TestWindowsBisyncAndCompatibilityJunctions(t *testing.T) {
	t.Run("no rule", junctionWithoutRule)
	for _, name := range []string{"My Music", "my music"} {
		t.Run("left out by the link: "+name, func(t *testing.T) { junctionLeftOut(t, name) })
	}
}

func syncJunction(t *testing.T, e *realEnv, step string) engine.Result {
	t.Helper()
	res := e.sync(false)
	t.Logf("%s: %v %q copied %d deleted %d %+v\n%s", step, res.Outcome, res.Message, res.Copied, res.Deleted, res.Transfers, strings.Join(res.Log, "\n"))
	if res.Outcome != engine.OK {
		t.Errorf("%s failed", step)
	}
	return res
}

// linkThrough previews and applies the link of e, and checks that the preview
// shows nothing under one of the names of hidden.
func linkThrough(t *testing.T, e *realEnv, hidden ...string) engine.Result {
	t.Helper()
	req := engine.LinkRequest{Local: e.local, Dest: e.remote, WorkDir: e.work, TrashRoot: e.trash, FiltersFile: e.filters}
	pv, err := e.runner.PreviewLink(context.Background(), req)
	t.Logf("preview: %+v, %v", pv, err)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range slices.Concat(pv.OnlyLocal, pv.OnlyRemote, pv.Differ) {
		for _, h := range hidden {
			if strings.HasPrefix(strings.ToLower(p), strings.ToLower(h)) {
				t.Errorf("the preview shows %q", p)
			}
		}
	}
	res, err := e.runner.ApplyLink(context.Background(), req, pv)
	t.Logf("link: %v %q %v\n%s", res.Outcome, res.Message, err, strings.Join(res.Log, "\n"))
	if err != nil || res.Outcome != engine.OK {
		t.Fatal("the first link failed")
	}
	return res
}

func junctionWithoutRule(t *testing.T) {
	e := newReal(t)
	music, untouched := musicJunction(t, e)
	e.write(e.local, "a.txt", "a")
	e.write(e.remote, "c.txt", "c")
	linkThrough(t, e, "My Music")
	untouched("first link")
	syncJunction(t, e, "sync without changes")
	untouched("sync without changes")
	e.write(e.local, "b.txt", "b")
	e.write(e.remote, "d.txt", "d")
	if err := os.Remove(filepath.Join(e.remote, "c.txt")); err != nil {
		t.Fatal(err)
	}
	syncJunction(t, e, "sync with changes")
	untouched("sync with changes")
	if got := ofTheName(t, e); len(got) != 0 {
		t.Errorf("the cloud got %v", got)
	}

	// A folder of the junction's name in the cloud, for example made on a
	// computer with another system.
	e.write(e.remote, "My Music/from-cloud.txt", "cloud")
	syncJunction(t, e, "sync with a cloud folder of the name")
	syncJunction(t, e, "the sync after it")
	inTarget, inCloud := listTree(t, music), e.exists(e.remote, "My Music/from-cloud.txt")
	if want := []string{"from-cloud.txt=cloud", "song.txt=song"}; !slices.Equal(inTarget, want) || inCloud {
		t.Errorf("target of the junction %v, want %v; the cloud still has the file: %v", inTarget, want, inCloud)
	}
	t.Logf("cloud: %v", listTree(t, e.remote))
	t.Logf("local: %v", listTree(t, e.local))
}

func junctionLeftOut(t *testing.T, name string) {
	e := newReal(t)
	throughJunctions(e)
	_, untouched := musicJunction(t, e)
	e.write(e.local, "a.txt", "a")
	e.write(e.remote, "c.txt", "c")
	// Already there at the first link, and an empty folder of a name that has
	// no shortcut here.
	e.write(e.remote, name+"/from-cloud.txt", "cloud")
	if err := os.MkdirAll(filepath.Join(e.remote, "MY VIDEOS", "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	cloud := []string{name + "/", name + "/from-cloud.txt=cloud"}
	check := func(step string, res engine.Result) {
		t.Helper()
		untouched(step)
		if got := ofTheName(t, e); !slices.Equal(got, cloud) {
			t.Errorf("%s: the cloud folder of the name is %v, want %v", step, got, cloud)
		}
		if e.exists(e.local, "MY VIDEOS") || !e.exists(e.remote, "MY VIDEOS/empty") {
			t.Errorf("%s: a folder of a left out name was copied or removed", step)
		}
		if !slices.Contains(res.Skipped, "My Music") {
			t.Errorf("%s: skipped %v", step, res.Skipped)
		}
	}
	check("first link", linkThrough(t, e, "my music", "my videos"))
	check("sync without changes", syncJunction(t, e, "sync without changes"))
	e.write(e.local, "b.txt", "b")
	e.write(e.remote, name+"/later.txt", "later")
	cloud = append(cloud, name+"/later.txt=later")
	if err := os.Remove(filepath.Join(e.remote, "c.txt")); err != nil {
		t.Fatal(err)
	}
	check("sync with changes", syncJunction(t, e, "sync with changes"))
	check("the sync after it", syncJunction(t, e, "the sync after it"))
	if e.exists(e.local, "c.txt") || e.read(e.remote, "b.txt") != "b" {
		t.Error("the other files did not sync")
	}
}

// A junction that appears after a link made without its rules stops the folder:
// nothing is written through it.
func TestWindowsJunctionThatAppearsLaterStopsTheSync(t *testing.T) {
	e := newReal(t)
	throughJunctions(e)
	e.write(e.local, "a.txt", "a")
	linkThrough(t, e)
	_, untouched := musicJunction(t, e)
	e.write(e.remote, "My Music/from-cloud.txt", "cloud")
	_, err := e.runner.Sync(context.Background(), e.req(false))
	var inner *engine.InnerMountError
	if !errors.As(err, &inner) {
		t.Errorf("sync: %v", err)
	}
	untouched("refused sync")
	if e.read(e.remote, "My Music/from-cloud.txt") != "cloud" {
		t.Error("the cloud file is gone")
	}
}
