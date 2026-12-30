package rclonecmd

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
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

// TestWindowsBisyncAndCompatibilityJunctions records what the real rclone does
// with such a junction, with and without a filter rule for its name. Without a
// rule it writes a cloud folder of that name through the junction and deletes
// the cloud file in the next run, so InnerMounts must not leave junctions out
// on their attributes alone.
func TestWindowsBisyncAndCompatibilityJunctions(t *testing.T) {
	t.Run("no rule", func(t *testing.T) { junctionRun(t, false) })
	t.Run("name filtered", func(t *testing.T) { junctionRun(t, true) })
}

func junctionRun(t *testing.T, filtered bool) {
	e := newReal(t)
	if filtered {
		f, err := os.OpenFile(e.filters, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString("- /My Music\n- /My Music/**\n"); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	music := filepath.Join(filepath.Dir(e.local), "Music")
	if err := os.Mkdir(music, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(music, "song.txt"), []byte("song"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(e.local, "My Music")
	compatJunction(t, link, music)
	e.write(e.local, "a.txt", "a")
	e.write(e.remote, "c.txt", "c")
	untouched := func(step string) {
		t.Helper()
		if got := listTree(t, music); !slices.Equal(got, []string{"song.txt=song"}) {
			t.Errorf("%s: the target of the junction changed: %v", step, got)
		}
		junctionStillThere(t, link)
		for _, p := range listTree(t, e.remote) {
			if strings.HasPrefix(p, "My Music") {
				t.Errorf("%s: the cloud got %q", step, p)
			}
		}
	}

	link1 := engine.LinkRequest{Local: e.local, Dest: e.remote, WorkDir: e.work, TrashRoot: e.trash, FiltersFile: e.filters}
	pv, err := e.runner.PreviewLink(context.Background(), link1)
	t.Logf("preview: %+v, %v", pv, err)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range slices.Concat(pv.OnlyLocal, pv.OnlyRemote, pv.Differ) {
		if strings.HasPrefix(p, "My Music") {
			t.Errorf("the preview shows %q", p)
		}
	}
	res, err := e.runner.ApplyLink(context.Background(), link1, pv)
	t.Logf("link: %v %q %v\n%s", res.Outcome, res.Message, err, strings.Join(res.Log, "\n"))
	if err != nil || res.Outcome != engine.OK {
		t.Fatal("the first link failed")
	}
	untouched("first link")

	sync := func(step string) {
		t.Helper()
		res := e.sync(false)
		t.Logf("%s: %v %q copied %d deleted %d %+v\n%s", step, res.Outcome, res.Message, res.Copied, res.Deleted, res.Transfers, strings.Join(res.Log, "\n"))
		if res.Outcome != engine.OK {
			t.Errorf("%s failed", step)
		}
	}
	sync("sync without changes")
	untouched("sync without changes")
	e.write(e.local, "b.txt", "b")
	e.write(e.remote, "d.txt", "d")
	if err := os.Remove(filepath.Join(e.remote, "c.txt")); err != nil {
		t.Fatal(err)
	}
	sync("sync with changes")
	untouched("sync with changes")

	// A folder of the junction's name in the cloud, for example made on a
	// computer with another system: nothing may be written through the junction.
	e.write(e.remote, "My Music/from-cloud.txt", "cloud")
	sync("sync with a cloud folder of the name")
	sync("the sync after it")
	junctionStillThere(t, link)
	inTarget, inCloud := listTree(t, music), e.exists(e.remote, "My Music/from-cloud.txt")
	want := []string{"song.txt=song"}
	if !filtered {
		want = []string{"from-cloud.txt=cloud", "song.txt=song"}
	}
	if !slices.Equal(inTarget, want) || inCloud != filtered {
		t.Errorf("target of the junction %v, want %v; the cloud still has the file: %v, want %v", inTarget, want, inCloud, filtered)
	}
	t.Logf("cloud: %v", listTree(t, e.remote))
	t.Logf("local: %v", listTree(t, e.local))
}
