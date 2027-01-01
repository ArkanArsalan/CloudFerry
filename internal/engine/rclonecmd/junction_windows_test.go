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
	e.runner.Shortcuts = winplatform.Shortcuts
}

// shortcut is one that Windows keeps in Documents in some language: its name and
// the folder of the profile it leads to.
type shortcut struct{ name, folder string }

// makeShortcuts puts the shortcuts into the local folder, each with a song in its
// target, and returns a check that no target and no junction changed.
func makeShortcuts(t *testing.T, e *realEnv, list ...shortcut) (untouched func(step string)) {
	t.Helper()
	var checks []func(step string)
	for _, sc := range list {
		target := filepath.Join(os.Getenv("USERPROFILE"), sc.folder) // newReal's own profile
		if err := os.MkdirAll(target, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "song.txt"), []byte("song"), 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(e.local, sc.name)
		compatJunction(t, link, target)
		checks = append(checks, func(step string) {
			t.Helper()
			if got := listTree(t, target); !slices.Equal(got, []string{"song.txt=song"}) {
				t.Errorf("%s: the target of %q changed: %v", step, sc.name, got)
			}
			junctionStillThere(t, link)
		})
	}
	return func(step string) {
		t.Helper()
		for _, check := range checks {
			check(step)
		}
	}
}

// musicJunction puts the shortcut "My Music" into the local folder.
func musicJunction(t *testing.T, e *realEnv) (music string, untouched func(step string)) {
	t.Helper()
	return filepath.Join(os.Getenv("USERPROFILE"), "Music"), makeShortcuts(t, e, shortcut{"My Music", "Music"})
}

// underName lists what root holds under the top folder name, in any spelling.
func underName(t *testing.T, root, name string) []string {
	t.Helper()
	return slices.DeleteFunc(listTree(t, root), func(p string) bool {
		first, _, _ := strings.Cut(p, "/")
		return !strings.EqualFold(first, name)
	})
}

// TestWindowsBisyncAndCompatibilityJunctions records what the real rclone does
// with such a junction. Without a rule it writes a cloud folder of that name
// through the junction and deletes the cloud file in the next run, so
// InnerMounts must not leave junctions out on their attributes alone. With the
// product's own checks the link leaves the name out, in any spelling.
func TestWindowsBisyncAndCompatibilityJunctions(t *testing.T) {
	t.Run("no rule", junctionWithoutRule)
	for _, c := range []struct {
		name  string
		list  []shortcut
		cloud []string // the spelling of each shortcut's cloud folder
		own   []string // files in the cloud that only look like they are under one
	}{
		{"English", []shortcut{{"My Music", "Music"}, {"My Videos", "Videos"}}, []string{"My Music", "MY VIDEOS"},
			[]string{"My Pictures/own.txt"}},
		{"English, other capitals", []shortcut{{"My Music", "Music"}}, []string{"my music"}, nil},
		{"German", []shortcut{{"Eigene Bilder", "Pictures"}, {"Eigene Musik", "Music"}, {"Eigene Videos", "Videos"}},
			[]string{"EIGENE BILDER", "eigene musik", "Eigene Videos"}, []string{"My Music/own.txt"}},
		{"French", []shortcut{{"Ma musique", "Music"}, {"Mes images", "Pictures"}, {"Mes vidéos", "Videos"}},
			[]string{"MA MUSIQUE", "Mes images", "MES VIDÉOS"},
			// é written as e and an accent is another folder on NTFS.
			[]string{"Mes vide\u0301os/own.txt"}},
		{"a name with a dot and brackets", []shortcut{{"Musik (alt) [1.0]", "Music"}}, []string{"musik (ALT) [1.0]"},
			[]string{"Musik (alt) 1.0/own.txt", "Musik alt [1a0]/own.txt"}},
	} {
		t.Run("left out by the link: "+c.name, func(t *testing.T) { junctionLeftOut(t, c.list, c.cloud, c.own) })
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
	if got := underName(t, e.remote, "My Music"); len(got) != 0 {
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

func junctionLeftOut(t *testing.T, list []shortcut, spelled, own []string) {
	e := newReal(t)
	throughJunctions(e)
	untouchedTargets := makeShortcuts(t, e, list...)
	e.write(e.local, "a.txt", "a")
	e.write(e.remote, "c.txt", "c")
	// Already there at the first link: a folder of each shortcut's name with a
	// file and, for the first, an empty folder in it.
	want := map[string][]string{}
	for i, name := range spelled {
		e.write(e.remote, name+"/from-cloud.txt", "cloud")
		want[name] = []string{name + "/", name + "/from-cloud.txt=cloud"}
		if i == 0 {
			if err := os.MkdirAll(filepath.Join(e.remote, name, "empty"), 0o700); err != nil {
				t.Fatal(err)
			}
			want[name] = []string{name + "/", name + "/empty/", name + "/from-cloud.txt=cloud"}
		}
	}
	for _, f := range own {
		e.write(e.remote, f, "own")
	}
	var names []string
	for _, sc := range list {
		names = append(names, sc.name)
	}
	check := func(step string, res engine.Result) {
		t.Helper()
		untouchedTargets(step)
		for _, name := range spelled {
			if got := underName(t, e.remote, name); !slices.Equal(got, want[name]) {
				t.Errorf("%s: the cloud folder %q is %v, want %v", step, name, got, want[name])
			}
		}
		for _, f := range own {
			if !e.exists(e.local, f) {
				t.Errorf("%s: %q did not sync", step, f)
			}
		}
		if !slices.Equal(res.Skipped, names) {
			t.Errorf("%s: skipped %q, want %q", step, res.Skipped, names)
		}
	}
	check("first link", linkThrough(t, e, names...))
	check("sync without changes", syncJunction(t, e, "sync without changes"))
	e.write(e.local, "b.txt", "b")
	e.write(e.remote, spelled[0]+"/later.txt", "later")
	want[spelled[0]] = append(want[spelled[0]], spelled[0]+"/later.txt=later")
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
	if !errors.As(err, &inner) || len(inner.Later) != 1 || !strings.Contains(err.Error(), "switch the folder off and on again") {
		t.Errorf("sync: %v", err)
	}
	untouched("refused sync")
	if e.read(e.remote, "My Music/from-cloud.txt") != "cloud" {
		t.Error("the cloud file is gone")
	}

	e.work = filepath.Join(filepath.Dir(e.work), "w-again") // a new first link, as a switch-on makes
	linkThrough(t, e, "My Music")
	untouched("new first link")
	syncJunction(t, e, "sync after the new first link")
	untouched("sync after the new first link")
	if e.read(e.remote, "My Music/from-cloud.txt") != "cloud" {
		t.Error("the cloud file is gone after the new first link")
	}
}

// A junction that appears while the names are checked, after the first look for
// junctions, stops the run or the link before rclone starts: rclone does not
// list a junction and would write through it.
func TestWindowsJunctionThatAppearsDuringTheCheck(t *testing.T) {
	for _, flow := range []string{"run", "re-link"} {
		t.Run(flow, func(t *testing.T) {
			e := newReal(t)
			throughJunctions(e)
			e.write(e.local, "a.txt", "a")
			linkThrough(t, e)
			var untouched func(string)
			appear := func() {
				_, untouched = musicJunction(t, e)
				e.write(e.remote, "My Music/from-cloud.txt", "cloud")
			}

			var err error
			if flow == "run" {
				e.runner.afterCheck = appear
				_, err = e.runner.Sync(context.Background(), e.req(false))
			} else {
				lst, gerr := filepath.Glob(filepath.Join(e.work, "*.lst*"))
				if gerr != nil || len(lst) == 0 {
					t.Fatalf("no listings to remove: %v %v", lst, gerr)
				}
				for _, f := range lst {
					if err := os.Remove(f); err != nil {
						t.Fatal(err)
					}
				}
				req := engine.LinkRequest{Local: e.local, Dest: e.remote, WorkDir: e.work, TrashRoot: e.trash, FiltersFile: e.filters}
				pv, perr := e.runner.PreviewLink(context.Background(), req)
				if perr != nil {
					t.Fatal(perr)
				}
				e.runner.afterCheck = appear
				_, err = e.runner.ApplyLink(context.Background(), req, pv)
			}

			var inner *engine.InnerMountError
			if untouched == nil || !errors.As(err, &inner) {
				t.Fatalf("%s: %v", flow, err)
			}
			untouched("refused " + flow)
			if e.read(e.remote, "My Music/from-cloud.txt") != "cloud" {
				t.Error("the cloud file is gone")
			}
		})
	}
}
